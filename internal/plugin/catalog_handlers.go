package plugin

import (
	"strings"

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
