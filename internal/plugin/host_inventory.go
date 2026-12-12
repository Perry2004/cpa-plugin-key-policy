package plugin

import (
	"encoding/json"
	"sync"
	"time"

	"cpa-key-policy/internal/policy"
)

// HostModels calls host.auth.models with {} and returns a copied RPC envelope.
// nil means probe mode, an older host, or an unavailable callback.
type HostModels func() []byte

const inventoryTTL = 5 * time.Second
const missInterval = time.Second

type inventoryCache struct {
	mu                    sync.Mutex
	load                  HostModels
	snapshot              *policy.Inventory
	expires, refreshAfter time.Time
	inflight              chan struct{}
	generation            uint64
	closed                bool
}

func (c *inventoryCache) invalidate() {
	c.mu.Lock()
	c.generation++
	c.snapshot = nil
	c.expires = time.Time{}
	c.refreshAfter = time.Time{}
	c.mu.Unlock()
}

func (c *inventoryCache) close() {
	c.mu.Lock()
	c.closed = true
	c.load = nil
	c.snapshot = nil
	done := c.inflight
	c.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Coalesce cold starts and refreshes, including unsuccessful loads. Never
// expose a stale snapshot after invalidation, even if a load was in flight.
func (c *inventoryCache) get(miss bool) *policy.Inventory {
	for {
		c.mu.Lock()
		if c.closed || c.load == nil {
			c.mu.Unlock()
			return nil
		}
		if done := c.inflight; done != nil {
			c.mu.Unlock()
			<-done
			miss = false
			continue
		}
		now := time.Now()
		if now.Before(c.expires) && (!miss || now.Before(c.refreshAfter)) {
			inv := c.snapshot
			c.mu.Unlock()
			return inv
		}
		done := make(chan struct{})
		c.inflight = done
		gen, load := c.generation, c.load
		c.mu.Unlock()

		inv := readInventory(load)

		c.mu.Lock()
		if gen == c.generation && !c.closed {
			c.snapshot = inv
			c.expires = time.Now().Add(inventoryTTL)
			c.refreshAfter = time.Now().Add(missInterval)
		}
		close(done)
		c.inflight = nil
		c.mu.Unlock()
		miss = false
	}
}

func readInventory(load HostModels) (inv *policy.Inventory) {
	// A failed optional callback must not strand waiters or take down static auth.
	defer func() {
		if recover() != nil {
			inv = nil
		}
	}()
	var env Envelope
	var result struct {
		Credentials []policy.Credential `json:"credentials"`
	}
	if json.Unmarshal(load(), &env) != nil || !env.OK || env.Error != nil ||
		json.Unmarshal(env.Result, &result) != nil || result.Credentials == nil {
		return nil
	}
	inv, _ = policy.NewInventory(result.Credentials)
	return inv
}

func (a *App) resolve(scopes []policy.KeyScope, model string) (policy.Resolution, bool) {
	inv := a.inventory.get(false)
	if r, ok := inv.Resolve(scopes, model); ok {
		return r, true
	}
	return a.inventory.get(true).Resolve(scopes, model)
}
