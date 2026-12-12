package policy

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestScopeValidation(t *testing.T) {
	for _, raw := range []string{
		"null", `[null]`, `[{}]`, `[{"provider":"*"}]`, `[{"provider":"codex","tier":"pro"}]`,
		`[{"provider":"x","group":""}]`, `[{"provider":"x","group":null}]`, `[{"provider":"x","group":"pro"}]`,
		`[{"provider":"x","group":"pro","auth_id":"A"}]`, `[{"provider":"x","auth_id":" "}]`,
		`[{"provider":"x","auth_id":"a","auth_id":"b"}]`, `[{"provider":"x","group":"classify:dev"}]`,
		`[{"provider":"x","auth_id":"a*"}]`,
	} {
		if _, err := DecodeScopes([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"{provider: x, auth_id: ''}", "{provider: x, group: pro}", "{provider: x, tier: pro}", "{provider: x, group: pro, auth_id: a}"} {
		if _, err := DecodeConfig([]byte("keys:\n  - id: test\n    scopes: [" + raw + "]")); err == nil {
			t.Fatalf("yaml accepted %s", raw)
		}
	}
	cfg, err := DecodeConfig([]byte(`keys:
 - id: alpha
   scopes:
    - {provider: CODEX}
    - {provider: codex}
    - {provider: Codex, auth_id: A}
    - {provider: Codex, auth_id: a}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Keys[0].Scopes
	if len(got) != 3 || got[0] != (KeyScope{Provider: "codex"}) || got[1].AuthID != "A" || got[2].AuthID != "a" {
		t.Fatal(got)
	}
}

func TestInventorySnapshotAndResolution(t *testing.T) {
	rows := []Credential{
		{ID: "a", Provider: "CODEX", Models: []string{"same", "a", "a"}},
		{ID: "b", Provider: "openai-compatible-router", Models: []string{"same", "or/team/a"}},
	}
	inv, err := NewInventory(rows)
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Models[0] = "spoof"
	inv.Credentials()[0].Models[0] = "spoof"
	scopes := []KeyScope{{Provider: "codex"}, {Provider: "router"}}
	for _, name := range []string{"spoof", "same", "a(bad)", "a-high", "team/a", "a(high)(low)"} {
		if _, ok := inv.Resolve(scopes, name); ok {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"a", "a(high)", "or/team/a"} {
		if r, ok := inv.Resolve(scopes, name); !ok || r.Model != name {
			t.Fatal(name, r)
		}
	}
	if _, ok := inv.Resolve([]KeyScope{{Provider: "codex", AuthID: "A"}}, "a"); ok {
		t.Fatal("case-insensitive pin")
	}
}

func TestMissingBuiltinDoesNotSwitchProviders(t *testing.T) {
	inv, err := NewInventory([]Credential{{ID: "x", Provider: "openai-compatible-codex", Models: []string{"chat"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := inv.Resolve([]KeyScope{{Provider: "codex"}}, "chat"); ok {
		t.Fatal("provider unexpectedly changed")
	}
}

func TestLegacyMixedCaseUsage(t *testing.T) {
	now := time.Now().UTC()
	w := UsageWindow{WindowStart: now, TotalUSD: 1.5, TotalTokens: 8, CacheCostUSD: 0.5, CacheReadTokens: 2, InputTokens: 3, OutputTokens: 3, CallCount: 1, UnpricedRequests: 1}
	windows := AliasUsageWindows{Daily: w, Weekly: w}
	data, _ := json.Marshal(UsageState{Daily: w, Weekly: w, ByAlias: map[string]AliasUsageWindows{
		"Gemini-4-neon-xhigh": windows, "gemini-4-neon-xhigh": windows,
	}})
	var restored UsageState
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	merged := restored.ByAlias["gemini-4-neon-xhigh"]
	if len(restored.ByAlias) != 1 || merged.Weekly != merged.Daily || merged.Daily.TotalUSD != 3 || merged.Daily.TotalTokens != 16 ||
		merged.Daily.CacheCostUSD != 1 || merged.Daily.CacheReadTokens != 4 || merged.Daily.InputTokens != 6 || merged.Daily.OutputTokens != 6 ||
		merged.Daily.CallCount != 2 || merged.Daily.UnpricedRequests != 2 || restored.Daily.TotalTokens != 8 {
		t.Fatal(restored)
	}
	l := newUsageLedger(func() time.Time { return now })
	l.loadFromState(map[string]*UsageState{"key": &restored})
	l.RecordCost("key", "GEMINI-4-NEON-XHIGH", 1, 0, 0, 1, 2, 1)
	l.RecordTokens("key", "Gemini-4-neon-xhigh", 3)
	key := KeyConfig{ID: "key", Models: []ModelRule{{Alias: "gemini-4-neon-xhigh", Provider: "antigravity"}}}
	rows := l.AliasUsage(key)
	if len(rows) != 1 || !rows[0].InConfig || rows[0].Provider != "antigravity" || rows[0].Weekly.TotalUSD != 4 ||
		rows[0].Daily.TotalTokens != 19 || len(l.snapshot()["key"].ByAlias) != 1 {
		t.Fatal(rows)
	}
	expired := w
	expired.WindowStart = now.Add(-8 * dayWindow)
	if mergeWindow(expired, w, now, false).TotalUSD != w.TotalUSD {
		t.Fatal("revived expired week")
	}
	// Expired zero-activity residuals not in config must not appear as ghost rows.
	l2 := newUsageLedger(func() time.Time { return now })
	l2.loadFromState(map[string]*UsageState{"key": {ByAlias: map[string]AliasUsageWindows{
		"retired-zero": {Daily: expired, Weekly: expired},
		"retired-live": {Daily: expired, Weekly: w},
	}}})
	got := l2.AliasUsage(KeyConfig{ID: "key"})
	if len(got) != 1 || got[0].Alias != "retired-live" || got[0].InConfig {
		t.Fatalf("expected only active residual, got %+v", got)
	}
}

func TestScopeStateAndLegacyMigration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	cfg.Keys = []KeyConfig{{ID: "legacy", Enabled: true, Models: []ModelRule{{Alias: "old", Provider: "codex", TargetModel: "target"}}}}
	s := NewStore()
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	key := s.Keys()[0]
	if len(key.Models) != 1 || len(key.Scopes) != 0 {
		t.Fatal(key)
	}
	key.Scopes = []KeyScope{{Provider: "Codex", AuthID: "Case"}}
	key.Models = nil
	if err := s.UpsertKey(key, true); err != nil {
		t.Fatal(err)
	}
	key.Scopes[0].AuthID = "mutation"
	if err := s.FlushUsage(); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(cfg.StateFile)
	if err != nil || st.Version != 1 || len(st.Keys[0].Models) != 0 || len(st.Aliases) != 1 || st.Keys[0].Scopes[0].AuthID != "Case" {
		t.Fatal(st, err)
	}
	next := NewStore()
	if err := next.Configure(Config{Enabled: true, StateFile: cfg.StateFile}); err != nil {
		t.Fatal(err)
	}
	got := next.Keys()[0]
	if len(got.Models) != 1 || got.Models[0].Alias != "old" || got.Scopes[0].Provider != "codex" {
		t.Fatal(got)
	}
}

func TestStalePatchCannotRestoreGrants(t *testing.T) {
	s := NewStore()
	cfg := Config{Enabled: true, StateFile: filepath.Join(t.TempDir(), "state.json"), Keys: []KeyConfig{{ID: "one", Enabled: true, Scopes: []KeyScope{{Provider: "codex"}}}}}
	if err := s.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	stale := s.Keys()[0]
	cleared := stale
	cleared.Scopes = nil
	if err := s.PatchKey(cleared); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchKey(stale); err == nil || len(s.Keys()[0].Scopes) != 0 {
		t.Fatal("stale grant restored")
	}
	if err := s.DeleteKey("one"); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchKey(stale); err == nil || len(s.Keys()) != 0 {
		t.Fatal("deleted key restored")
	}
}

func TestNativeProviderIdentity(t *testing.T) {
	for _, provider := range []string{"meta", "copilot", "devin", "google-ultra", "codex"} {
		compat := "openai-compatible-" + provider
		inv, err := NewInventory([]Credential{{ID: "one", Provider: compat, Models: []string{"m"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := inv.Resolve([]KeyScope{{Provider: provider}}, "m"); ok {
			t.Fatal(provider)
		}
		if _, ok := inv.Resolve([]KeyScope{{Provider: compat}}, "m"); !ok {
			t.Fatal(compat)
		}
	}
}

func TestResidualActivity(t *testing.T) {
	now := time.Now().UTC()
	l := newUsageLedger(func() time.Time { return now })
	l.RecordCost("k", "free", 0, 0, 0, 0, 0, 1)
	l.RecordCost("k", "unpriced", 0, 0, 0, 0, 0, 0, true)
	l.RecordTokens("k", "tokens", 2)
	l.RecordCost("k", "empty", 0, 0, 0, 0, 0, 0)
	k := KeyConfig{ID: "k"}
	rows := l.AliasUsage(k)
	if len(rows) != 3 || rows[0].Alias != "free" || rows[1].Alias != "tokens" || rows[2].Alias != "unpriced" {
		t.Fatal(rows)
	}
	now = now.Add(weekWindow)
	if rows = l.AliasUsage(k); len(rows) != 0 {
		t.Fatal(rows)
	}
}

func TestDifferentWeeklyStartsSurviveReload(t *testing.T) {
	now := time.Now().UTC()
	l := newUsageLedger(func() time.Time { return now })
	l.loadFromState(map[string]*UsageState{"k": {ByAlias: map[string]AliasUsageWindows{
		"Name": {Weekly: UsageWindow{WindowStart: now.Add(-6 * dayWindow), CallCount: 3}},
		"name": {Weekly: UsageWindow{WindowStart: now.Add(-2 * dayWindow), CallCount: 5}},
	}}})
	b, err := json.Marshal(l.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var restored map[string]*UsageState
	if err = json.Unmarshal(b, &restored); err != nil {
		t.Fatal(err)
	}
	l.loadFromState(restored)
	for _, want := range []int64{8, 5, 5, 5, 5, 0} {
		rows := l.AliasUsage(KeyConfig{ID: "k"})
		if want == 0 {
			if len(rows) != 0 {
				t.Fatal(rows)
			}
		} else if len(rows) != 1 || rows[0].Weekly.CallCount != want {
			t.Fatal(rows, want)
		}
		now = now.Add(dayWindow)
	}
}
