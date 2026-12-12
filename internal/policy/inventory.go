package policy

import (
	"errors"
	"regexp"
	"sort"
	"strings"
)

type Credential struct {
	ID       string   `json:"id"`
	Provider string   `json:"provider"`
	Models   []string `json:"models"`
}

// Inventory owns its slices and maps. Readers never mutate a published generation.
type Inventory struct {
	credentials []Credential
	providers   map[string]bool
	models      map[string][]int
}

func NewInventory(rows []Credential) (*Inventory, error) {
	inv := &Inventory{providers: map[string]bool{}, models: map[string][]int{}}
	ids := map[string]bool{}
	for i, c := range rows {
		c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
		if c.Provider == "" || strings.TrimSpace(c.ID) == "" || ids[c.ID] || c.Models == nil {
			return nil, errors.New("incomplete or conflicting host credential")
		}
		ids[c.ID] = true
		inv.providers[c.Provider] = true
		seen := map[string]bool{}
		models := make([]string, 0, len(c.Models))
		for _, m := range c.Models {
			if m == "" || m != strings.TrimSpace(m) || strings.ContainsAny(m, "\x00\r\n") {
				return nil, errors.New("invalid registered model")
			}
			if seen[m] {
				continue
			}
			seen[m] = true
			models = append(models, m)
			inv.models[m] = append(inv.models[m], i)
		}
		sort.Strings(models)
		c.Models = models
		inv.credentials = append(inv.credentials, c)
	}
	return inv, nil
}

func (inv *Inventory) Credentials() []Credential {
	out := make([]Credential, len(inv.credentials))
	for i, c := range inv.credentials {
		c.Models = append([]string{}, c.Models...)
		out[i] = c
	}
	return out
}

var thinkingSuffix = regexp.MustCompile(`^([^()]+)\((none|minimal|low|medium|high|xhigh|max|auto|[0-9]{1,9})\)$`)

func ModelBase(m string) string {
	if match := thinkingSuffix.FindStringSubmatch(m); match != nil {
		return match[1]
	}
	return m
}

// Resolve preserves registered prefixes and allows only an exact registered ID
// or a supported modifier on a registered base. Never guess across providers.
type Resolution struct {
	Provider, Model string
	Grants          map[string][]KeyScope
}

func (inv *Inventory) Resolve(scopes []KeyScope, model string) (Resolution, bool) {
	if inv == nil || len(scopes) == 0 {
		return Resolution{}, false
	}
	indices := inv.models[model]
	if len(indices) == 0 {
		indices = inv.models[ModelBase(model)]
	}
	var r Resolution
	for _, i := range indices {
		c := inv.credentials[i]
		for _, s := range scopes {
			provider := s.Provider
			if !inv.providers[provider] && CompatibilityName(provider) {
				provider = "openai-compatible-" + provider
			}
			if provider != c.Provider || (s.AuthID != "" && s.AuthID != c.ID) {
				continue
			}
			if r.Provider != "" && r.Provider != c.Provider {
				return Resolution{}, false
			}
			if r.Grants == nil {
				r = Resolution{c.Provider, model, make(map[string][]KeyScope)}
			}
			r.Grants[c.ID] = append(r.Grants[c.ID], s)
		}
	}
	return r, r.Provider != ""
}

func (inv *Inventory) Models(scopes []KeyScope) map[string]string {
	out := map[string]string{}
	if inv != nil && len(scopes) > 0 {
		for m := range inv.models {
			if r, ok := inv.Resolve(scopes, m); ok {
				out[m] = r.Provider
			}
		}
	}
	return out
}

// CompatibilityName reports whether a legacy name may identify a compatibility
// channel. A missing built-in must retain its native identity.
func CompatibilityName(provider string) bool {
	switch provider {
	case "codex", "antigravity", "claude", "gemini", "gemini-cli", "vertex", "aistudio", "kimi", "xai",
		"meta", "copilot", "devin", "google-ultra", "kimi-ai", "kimi.ai", "kimi.com":
		return false
	default:
		return !strings.HasPrefix(provider, "openai-compatible-")
	}
}
