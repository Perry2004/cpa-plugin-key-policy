package plugin

import (
	"net/http"
	"sort"
	"strings"
	"unicode"

	"cpa-key-policy/internal/policy"
)

type descriptor struct {
	ID       string   `json:"id"`
	Provider string   `json:"provider"`
	Count    int      `json:"model_count"`
	Models   []string `json:"models"`
}

func (a *App) inventoryResponse() ManagementResponse {
	inv := a.inventory.get(false)
	rows := []descriptor{}
	if inv != nil {
		for _, c := range inv.Credentials() {
			rows = append(rows, descriptor{c.ID, c.Provider, len(c.Models), c.Models})
		}
	}
	resp := jsonResponse(200, map[string]any{"host_inventory_available": inv != nil, "credentials": rows})
	resp.Headers.Set("Cache-Control", "no-store")
	return resp
}

type discoveryModel struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Limit       int      `json:"inputTokenLimit"`
	Methods     []string `json:"supportedGenerationMethods"`
}

var effortLevels = []string{"low", "medium", "high", "xhigh", "max"}

func displayName(id string) string {
	for _, level := range effortLevels {
		if base, ok := strings.CutSuffix(id, "-"+level); ok {
			words := strings.Split(base, "-")
			for i, w := range words {
				words[i] = capitalize(w)
			}
			return strings.Join(words, " ") + " (" + capitalize(level) + ")"
		}
	}
	return id
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

func chatModel(id string) bool {
	id = strings.ToLower(id)
	id = id[strings.LastIndex(id, "/")+1:]
	return !strings.HasPrefix(id, "tab_") && !strings.HasPrefix(id, "gpt-image-") &&
		id != "codex-auto-review" && !strings.Contains(id, "-image") && !strings.Contains(id, "-nano-banana")
}

func (a *App) antigravityModels() ManagementResponse {
	unavailable := func() ManagementResponse {
		resp := jsonError(http.StatusServiceUnavailable, "catalog_unavailable", "Model catalog unavailable")
		resp.Headers.Set("Cache-Control", "no-store")
		return resp
	}
	if !a.store.Enabled() {
		return unavailable()
	}
	inv := a.inventory.get(false)
	if inv == nil {
		return unavailable()
	}
	var key *policy.KeyConfig
	for _, k := range a.store.Keys() {
		if k.ID == "Antigravity" && k.Enabled {
			key = &k
			break
		}
	}
	if key == nil {
		return unavailable()
	}
	visible := map[string]bool{}
	for _, ref := range key.Aliases {
		visible[ref.Alias] = true
	}
	for model := range inv.Models(key.Scopes) {
		if _, explicit := key.ModelForAlias(model); !explicit && chatModel(model) {
			visible[model] = true
		}
	}
	ids := make([]string, 0, len(visible))
models:
	for id := range visible {
		for _, level := range effortLevels {
			if visible[id+"-"+level] {
				continue models
			}
		}
		ids = append(ids, id)
	}
	const first = "gemini-4-neon-high"
	sort.Slice(ids, func(i, j int) bool {
		if ids[i] == first || ids[j] == first {
			return ids[i] == first && ids[j] != first
		}
		return ids[i] < ids[j]
	})
	out := make([]discoveryModel, 0, len(ids))
	for _, id := range ids {
		out = append(out, discoveryModel{"models/" + id, displayName(id), 500000, []string{"generateContent", "streamGenerateContent"}})
	}
	resp := jsonResponse(200, map[string]any{"models": out})
	resp.Headers.Set("Cache-Control", "no-store")
	return resp
}

// Only annotate historical rows still covered by a live, unambiguous scope.
// The ledger folds case, whereas registered model IDs are case sensitive.
func (a *App) annotateDynamicUsage(key policy.KeyConfig, rows []policy.AliasUsageEntry) {
	if !key.Enabled || len(key.Scopes) == 0 {
		return
	}
	inv := a.inventory.get(false)
	byName := map[string]string{}
	models := inv.Models(key.Scopes)
	for m := range models {
		k := strings.ToLower(m)
		if _, seen := byName[k]; seen {
			byName[k] = ""
		} else {
			byName[k] = m
		}
	}
	for i := range rows {
		row := &rows[i]
		if row.InConfig {
			continue
		}
		base := row.Alias
		name, registered := byName[base]
		if !registered {
			base = policy.ModelBase(row.Alias)
			name = byName[base]
		}
		if name == "" {
			continue
		}
		row.Provider = models[name]
		row.TargetModel = name + strings.TrimPrefix(row.Alias, base)
		row.Dynamic = true
		row.InConfig = true
		row.BillingMode = "tokens"
	}
}
