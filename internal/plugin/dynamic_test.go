package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cpa-key-policy/internal/policy"
)

func dynamicCall[T any](t *testing.T, a *App, method string, input any) T {
	t.Helper()
	req, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := a.HandleMethod(method, req)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := unmarshalOK(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func fixtureInventory() []byte {
	return []byte(`{"ok":true,"result":{"credentials":[
 {"id":"ABC","auth_index":"private-index","provider":"codex","models":["shared","fast","gpt-5-codex","unknown","gpt-image-2","codex-auto-review","gpt-image-3","tab_x","base","base-high","base-tiered","abc-image","gemini-nano-banana-3","gemini-4-neon-high"],"secret":"sensitive"},
 {"id":"def","provider":"codex","models":["shared","gpt-5-codex","other"]},
 {"id":"alt","provider":"openai-compatible-router","models":["or/team/test","shared"]}
 ]}}`)
}

func configureScopes(t *testing.T, scopes string) (*App, http.Header) {
	t.Helper()
	a, plain := configureTestApp(t)
	a.inventory.load = fixtureInventory
	resp := a.patchKey([]byte(`{"id":"team-a","scopes":` + scopes + `}`))
	if resp.StatusCode != 200 {
		t.Fatal(string(resp.Body))
	}
	return a, http.Header{"Authorization": {"Bearer " + plain}}
}

func authFor(t *testing.T, a *App, h http.Header, m string) FrontendAuthResponse {
	t.Helper()
	return dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{Method: "POST", Path: "/v1/chat/completions", Headers: h, Body: []byte(`{"model":"` + m + `"}`)})
}

func TestDynamicAuthRouteAndPatch(t *testing.T) {
	a, h := configureScopes(t, `[{"provider":"CODEX","auth_id":"ABC"},{"provider":"codex","auth_id":"ABC"},{"provider":"router"}]`)
	if !a.registration().Capabilities.SchedulerAcrossPriorities {
		t.Fatal("priority filter disabled")
	}
	for _, tc := range []struct{ model, provider, target string }{
		{"gpt-5-codex(high)", "codex", "gpt-5-codex(high)"},
		{"or/team/test", "openai-compatible-router", "or/team/test"},
		{"fast", "codex", "gpt-5-codex"},
		{"shared", "", ""}, {"other", "", ""}, {"new", "", ""}, {"gpt-5-codex(nonsense)", "", ""},
	} {
		auth := authFor(t, a, h, tc.model)
		route := dynamicCall[ModelRouteResponse](t, a, MethodModelRoute, ModelRouteRequest{Headers: h, RequestedModel: tc.model})
		if tc.provider == "" {
			if auth.Authenticated || auth.DenyStatusCode != 403 || auth.DenyMessage == "" || route.Handled {
				t.Fatalf("%s %+v %+v", tc.model, auth, route)
			}
		} else if !auth.Authenticated || !route.Handled || route.TargetKind != "provider" || route.Target != tc.provider || route.TargetModel != tc.target {
			t.Fatalf("%s %+v %+v", tc.model, auth, route)
		}
	}
	if r := authFor(t, a, nil, "unknown"); r.Authenticated || r.DenyStatusCode != 0 {
		t.Fatal(r)
	}
	if r := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{Headers: h, Path: "/v1beta/models/or/team/test:generateContent", Body: []byte("{}")}); !r.Authenticated {
		t.Fatal(r)
	}
	for _, body := range []string{`{}`, `{"tool":{"model":"fast"}}`, `{"model":"fast","model":"other"}`} {
		if r := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{Headers: h, Body: []byte(body)}); r.DenyStatusCode != 403 {
			t.Fatal(r)
		}
	}
	for _, bad := range []string{"null", `[{"provider":"codex","auth_id":""}]`} {
		if resp := a.patchKey([]byte(`{"id":"team-a","scopes":` + bad + `}`)); resp.StatusCode != 400 {
			t.Fatal(string(resp.Body))
		}
	}
	if r := a.patchKey([]byte(`{"id":"team-a","name":"changed"}`)); r.StatusCode != 200 {
		t.Fatal(string(r.Body))
	}
	k := a.store.Keys()[0]
	if len(k.Scopes) != 2 || len(k.Models) != 1 || len(a.store.AliasesSnapshot()) != 1 {
		t.Fatal(k)
	}
	if r := a.patchKey([]byte(`{"id":"team-a","scopes":[]}`)); r.StatusCode != 200 {
		t.Fatal(string(r.Body))
	}
	if len(a.store.Keys()[0].Scopes) != 0 || authFor(t, a, h, "unknown").Authenticated || !authFor(t, a, h, "fast").Authenticated {
		t.Fatal("clear altered explicit grants")
	}
}

func TestScopedWebSocketTurns(t *testing.T) {
	a, h := configureScopes(t, `[{"provider":"codex","auth_id":"ABC"}]`)
	upgrade := h.Clone()
	upgrade.Add("Upgrade", "websocket")
	upgrade.Add("Connection", "keep-alive")
	upgrade.Add("Connection", "Upgrade")
	req := FrontendAuthRequest{Method: "GET", Path: "/v1/responses", Headers: upgrade}
	auth := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, req)
	if !auth.Authenticated || auth.Principal != "team-a" || auth.Metadata["requested_model"] != "" {
		t.Fatal("expected a model-less handshake with the scoped principal")
	}
	// CPA authenticates each turn as a POST and derives caller_scope from
	// the principal. Exercise correlation without the original headers.
	for _, model := range []string{"gpt-5-codex", "other"} {
		allowed := model == "gpt-5-codex"
		turn := FrontendAuthRequest{Method: "POST", Path: req.Path, Headers: h, Body: []byte(`{"type":"response.create","model":"` + model + `"}`)}
		got := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, turn)
		if got.Authenticated != allowed || (!allowed && got.DenyStatusCode != 403) || (allowed && got.Principal != auth.Principal) {
			t.Fatalf("unexpected turn authentication for %s", model)
		}
		meta := map[string]any{"caller_scope": policy.CallerScope(auth.Principal), "requested_model": model}
		route := dynamicCall[ModelRouteResponse](t, a, MethodModelRoute, ModelRouteRequest{Metadata: meta, RequestedModel: model, Stream: true})
		if route.Handled != allowed || (allowed && (route.Target != "codex" || route.TargetModel != model)) {
			t.Fatal(model, route)
		}
		pick := dynamicCall[SchedulerPickResponse](t, a, MethodSchedulerPick, SchedulerPickRequest{
			Model: model, Options: SchedulerPickOptions{Metadata: meta},
			Candidates: []SchedulerAuthCandidate{{ID: "def", Provider: "codex", Priority: 10}, {ID: "ABC", Provider: "codex"}},
		})
		if !pick.Handled || (allowed && pick.AuthID != "ABC") || (!allowed && (!pick.Reject || pick.RejectHTTPStatus != 403)) {
			t.Fatal(model, pick)
		}
	}
}

func TestScopedWebSocketLimits(t *testing.T) {
	for _, tc := range []struct{ setting, reason string }{
		{`"enabled":false`, "key_disabled"},
		{`"rpm":1`, "rpm_exceeded"},
		{`"daily_limit_tokens":1`, "daily_tokens_exceeded"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			a, h := configureScopes(t, `[{"provider":"codex"}]`)
			if resp := a.patchKey([]byte(`{"id":"team-a",` + tc.setting + `}`)); resp.StatusCode != 200 {
				t.Fatal(resp.StatusCode)
			}
			h.Set("Upgrade", "websocket")
			h.Set("Connection", "Upgrade")
			req := FrontendAuthRequest{Method: "GET", Path: "/openai/v1/responses", Headers: h}
			if tc.reason != "key_disabled" {
				if !dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, req).Authenticated {
					t.Fatal("initial handshake rejected")
				}
				dynamicCall[UsageHandleResponse](t, a, MethodUsageHandle, UsageHandleRequest{Provider: "codex", APIKey: "team-a", Model: "gpt-5-codex", Detail: UsageDetail{InputTokens: 2}})
			}
			if d := a.store.Authenticate(req.Method, req.Path, h, nil, nil); d.Allowed || d.Reason != tc.reason {
				t.Fatalf("got %q, want %q", d.Reason, tc.reason)
			}
			if got := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, req); got.Authenticated || got.DenyStatusCode != 403 {
				t.Fatal("expected handshake denial")
			}
		})
	}
}

func TestScopedScheduler(t *testing.T) {
	for _, scope := range []string{`{"provider":"codex"}`, `{"provider":"codex","auth_id":"ABC"}`} {
		a, h := configureScopes(t, "["+scope+"]")
		req := SchedulerPickRequest{Model: "gpt-5-codex", Options: SchedulerPickOptions{Headers: h}, Candidates: []SchedulerAuthCandidate{
			{ID: "alt", Provider: "openai-compatible-router", Priority: 100},
			{ID: "unregistered", Provider: "codex", Priority: 90},
			{ID: "def", Provider: "codex", Priority: 10, Attributes: map[string]string{"plan_type": "pro"}},
			{ID: "ABC", Provider: "codex", Priority: 1, Attributes: map[string]string{"plan_type": "prolite"}},
		}}
		want := "ABC"
		if scope == `{"provider":"codex"}` {
			want = "def"
		}
		for _, global := range []bool{false, true} {
			if err := a.store.SetGlobalWeightedRoundRobin(global); err != nil {
				t.Fatal(err)
			}
			if r := schedulerPickForTest(t, a, req); r.AuthID != want {
				t.Fatal(scope, r)
			}
			req.Options = SchedulerPickOptions{Metadata: map[string]any{"caller_scope": policy.CallerScope("team-a"), "requested_model": req.Model}}
			if r := schedulerPickForTest(t, a, req); r.AuthID != want {
				t.Fatal(scope, r)
			}
		}
		req.Candidates = req.Candidates[:2]
		for _, candidates := range [][]SchedulerAuthCandidate{req.Candidates, nil, {{ID: "ABC", Provider: "codex", Weight: 0}}} {
			req.Candidates = candidates
			r := dynamicCall[SchedulerPickResponse](t, a, MethodSchedulerPick, req)
			if !r.Handled || !r.Reject || r.RejectHTTPStatus != 403 || r.RejectCode != "policy_denied" || r.AuthID != "" || r.RejectReason != "Model unavailable for this key" {
				t.Fatal(scope, r)
			}
		}
	}
}

func TestPinnedAliasDoesNotWiden(t *testing.T) {
	for _, scopes := range []string{`[]`, `[{"provider":"codex"}]`} {
		a, h := configureScopes(t, scopes)
		if err := a.store.UpsertAlias(policy.AliasMapping{Alias: "fast", Targets: []policy.AliasTarget{{Provider: "codex", Group: "team", TargetModel: "gpt-5-codex"}}}); err != nil {
			t.Fatal(err)
		}
		req := SchedulerPickRequest{Model: "gpt-5-codex", Options: SchedulerPickOptions{Headers: h, Metadata: map[string]any{"requested_model": "fast"}}, Candidates: []SchedulerAuthCandidate{{ID: "ABC", Provider: "codex", Attributes: map[string]string{"plan_type": "free"}}}}
		if r := dynamicCall[SchedulerPickResponse](t, a, MethodSchedulerPick, req); !r.Reject || r.RejectHTTPStatus != 403 {
			t.Fatal(r)
		}
		req.Candidates[0].Attributes["plan_type"] = "team"
		if r := schedulerPickForTest(t, a, req); r.AuthID != "ABC" {
			t.Fatal(r)
		}
	}
}

func TestDynamicUsageAndLimits(t *testing.T) {
	for _, limit := range []string{`"daily_limit_usd":0.000001`, `"weekly_limit_usd":0.000001`, `"daily_limit_tokens":1`, `"weekly_limit_tokens":1`, `"rpm":1`} {
		a, h := configureScopes(t, `[{"provider":"codex"}]`)
		if resp := a.patchKey([]byte(`{"id":"team-a",` + limit + `}`)); resp.StatusCode != 200 {
			t.Fatal(string(resp.Body))
		}
		if !authFor(t, a, h, "gpt-5-codex").Authenticated {
			t.Fatal(limit)
		}
		for _, m := range []string{"gpt-5-codex", "unknown", "Fast", "FAST"} {
			dynamicCall[UsageHandleResponse](t, a, MethodUsageHandle, UsageHandleRequest{Provider: "codex", APIKey: "team-a", Model: m, Alias: m, Detail: UsageDetail{InputTokens: 7, OutputTokens: 3}})
		}
		if authFor(t, a, h, "gpt-5-codex").DenyStatusCode != 403 {
			t.Fatal(limit)
		}
		var data struct {
			Aliases []policy.AliasUsageEntry `json:"aliases"`
		}
		if err := json.Unmarshal(a.keyUsage("team-a").Body, &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Aliases) != 3 {
			t.Fatal(data)
		}
		for _, r := range data.Aliases {
			if !r.InConfig || r.Provider != "codex" || r.Dynamic != (r.Alias != "fast") {
				t.Fatal(r)
			}
			switch r.Alias {
			case "unknown":
				if r.Daily.UnpricedRequests != 1 || r.Weekly.TotalTokens != 10 {
					t.Fatal(r)
				}
			case "fast":
				if r.Daily.CallCount != 2 || r.Daily.TotalTokens != 20 {
					t.Fatal(r)
				}
			case "gpt-5-codex":
				if r.Daily.TotalUSD < 0.00000999 || r.Daily.TotalUSD > 0.00001001 {
					t.Fatal(r)
				}
			}
		}
	}
}

func TestAntigravityDiscoveryAndInventory(t *testing.T) {
	a, _ := configureScopes(t, `[]`)
	get := func(path string) ManagementResponse {
		return dynamicCall[ManagementResponse](t, a, MethodManagementHandle, ManagementRequest{Method: "GET", Path: "/v0/management/plugins/cpa-key-policy/" + path})
	}
	if get("antigravity-models").StatusCode != 503 {
		t.Fatal("missing policy")
	}
	if r := a.createKey([]byte(`{"id":"Antigravity","enabled":false,"scopes":[{"provider":"codex","auth_id":"ABC"}],"models":[{"alias":"gpt-image-2","provider":"codex","target_model":"gpt-image-2"},{"alias":"manual","provider":"codex","target_model":"upstream"}]}`)); r.StatusCode != 201 {
		t.Fatal(string(r.Body))
	}
	if get("antigravity-models").StatusCode != 503 {
		t.Fatal("disabled policy")
	}
	if r := a.patchKey([]byte(`{"id":"Antigravity","enabled":true}`)); r.StatusCode != 200 {
		t.Fatal(string(r.Body))
	}
	r := get("antigravity-models")
	var data struct {
		Models []discoveryModel `json:"models"`
	}
	if err := json.Unmarshal(r.Body, &data); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range data.Models {
		if m.Limit != 500000 || !reflect.DeepEqual(m.Methods, []string{"generateContent", "streamGenerateContent"}) {
			t.Fatal(m)
		}
		names = append(names, m.Name)
	}
	if !reflect.DeepEqual(names, []string{"models/gemini-4-neon-high", "models/base-high", "models/base-tiered", "models/fast", "models/gpt-5-codex", "models/gpt-image-2", "models/manual", "models/shared", "models/unknown"}) || data.Models[0].DisplayName != "Gemini 4 Neon (High)" {
		t.Fatal(names)
	}
	body := get("inventory").Body
	if bytes.Contains(body, []byte("private-index")) || bytes.Contains(body, []byte("sensitive")) || !bytes.Contains(body, []byte("model_count")) {
		t.Fatal(string(body))
	}
	a.inventory.close()
	if get("antigravity-models").StatusCode != 503 || !bytes.Contains(get("inventory").Body, []byte(`"host_inventory_available":false`)) {
		t.Fatal("host unavailable")
	}
}

func TestHostCacheConcurrentRefreshAndDrain(t *testing.T) {
	var count atomic.Int32
	c := inventoryCache{load: func() []byte { count.Add(1); return fixtureInventory() }}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.get(true) == nil {
				t.Error("no inventory")
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	c.refreshAfter = time.Time{}
	c.get(true)
	c.get(true)
	if count.Load() != 2 {
		t.Fatal("miss storm", count.Load())
	}
	c.invalidate()
	c.get(false)
	if count.Load() != 3 {
		t.Fatal("invalidation")
	}
	c.expires = time.Time{}
	c.get(false)
	if count.Load() != 4 {
		t.Fatal("ttl")
	}
	started, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c.invalidate()
	c.load = func() []byte { close(started); <-release; return fixtureInventory() }
	wg.Add(1)
	go func() { defer wg.Done(); c.get(false) }()
	<-started
	go func() { c.close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("closed during callback")
	case <-time.After(10 * time.Millisecond):
	}
	close(release)
	<-closed
	wg.Wait()
	if c.get(false) != nil {
		t.Fatal("snapshot published after shutdown")
	}
}

func TestStaticHostFallback(t *testing.T) {
	for _, load := range []HostModels{nil, func() []byte { return []byte(`{"ok":false}`) }, func() []byte { return []byte(`{"ok":true,"result":{"credentials":[{}]}}`) }, func() []byte { panic("host") }} {
		a, h := configureScopes(t, `[{"provider":"codex"}]`)
		a.inventory.load = load
		if authFor(t, a, h, "gpt-5-codex").DenyStatusCode != 403 || !authFor(t, a, h, "fast").Authenticated {
			t.Fatal("fallback")
		}
	}
}

func TestScopedWeightedPoolAndCallerScope(t *testing.T) {
	a, _ := configureScopes(t, `[{"provider":"codex"}]`)
	if err := a.store.SetGlobalWeightedRoundRobin(true); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("cli-proxy-api:caller-scope:v1\x00team-a"))
	req := SchedulerPickRequest{Model: "gpt-5-codex", Options: SchedulerPickOptions{Metadata: map[string]any{
		"caller_scope": hex.EncodeToString(sum[:]),
	}}, Candidates: []SchedulerAuthCandidate{
		{ID: "alt", Provider: "openai-compatible-router", Priority: 999},
		{ID: "ABC", Provider: "codex", Weight: 3},
		{ID: "def", Provider: "codex", Weight: 1},
	}}
	picks := map[string]int{}
	for i := 0; i < 20; i++ {
		picks[schedulerPickForTest(t, a, req).AuthID]++
	}
	if picks["ABC"] != 15 || picks["def"] != 5 {
		t.Fatal(picks)
	}
	if resp := a.patchKey([]byte(`{"id":"team-a","scopes":[{"provider":"codex","auth_id":"ABC"}]}`)); resp.StatusCode != 200 {
		t.Fatal(string(resp.Body))
	}
	if r := schedulerPickForTest(t, a, req); r.AuthID != "ABC" {
		t.Fatal(r)
	}
	req.Candidates = []SchedulerAuthCandidate{{ID: "def", Provider: "codex", Weight: 1}}
	if r := dynamicCall[SchedulerPickResponse](t, a, MethodSchedulerPick, req); !r.Reject {
		t.Fatal(r)
	}
}

func TestRefreshInvalidation(t *testing.T) {
	a, h := configureScopes(t, `[{"provider":"codex"}]`)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	a.inventory.load = func() []byte {
		// The callback can reenter unrelated policy and management reads.
		_ = a.store.Keys()
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return []byte(`{"ok":true,"result":{"credentials":[]}}`)
		}
		return fixtureInventory()
	}
	done := make(chan *policy.Inventory)
	go func() { done <- a.inventory.get(false) }()
	<-started
	if r := a.patchKey([]byte(`{"id":"team-a","scopes":[{"provider":"codex","auth_id":"ABC"}]}`)); r.StatusCode != 200 {
		t.Fatal(string(r.Body))
	}
	close(release)
	if inv := <-done; inv == nil || len(inv.Credentials()) != 3 || calls.Load() != 2 {
		t.Fatal("accepted stale inventory")
	}
	if !authFor(t, a, h, "unknown").Authenticated || authFor(t, a, h, "other").Authenticated {
		t.Fatal("auth_id pin did not isolate credential")
	}
	if r := a.patchKey([]byte(`{"id":"team-a","scopes":[{"provider":"codex","group":"pro"}]}`)); r.StatusCode != 400 {
		t.Fatal("expected group scope to be rejected")
	}
}

func TestScopedRouteConcurrency(t *testing.T) {
	a, h := configureScopes(t, `[{"provider":"codex"},{"provider":"openai-compatible-router"}]`)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		model, want := "gpt-5-codex(high)", "codex"
		if i%2 == 1 {
			model, want = "or/team/test", "openai-compatible-router"
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			auth, err := a.authenticate(mustMarshal(FrontendAuthRequest{Headers: h, Body: mustMarshal(map[string]string{"model": model})}))
			var decision FrontendAuthResponse
			if err != nil || unmarshalOK(auth, &decision) != nil || !decision.Authenticated {
				t.Errorf("auth %s", model)
				return
			}
			routed, err := a.routeModel(mustMarshal(ModelRouteRequest{RequestedModel: model, Metadata: map[string]any{"caller_scope": policy.CallerScope("team-a")}}))
			var route ModelRouteResponse
			if err != nil || unmarshalOK(routed, &route) != nil || route.Target != want || route.TargetModel != model {
				t.Errorf("route %s: %+v", model, route)
			}
		}()
	}
	wg.Wait()
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestScopedProtocolAndForks(t *testing.T) {
	a, h := configureScopes(t, `[{"provider":"antigravity"}]`)
	a.inventory.load = func() []byte {
		return []byte(`{"ok":true,"result":{"credentials":[{"id":"a","provider":"antigravity","models":["gemini-4-neon","gemini-4-neon-high","gemini-4-neon-xhigh","gemini-4-carbon","gemini-4-carbon-high","gemini-4-hydrogen","gemini-4-hydrogen-xhigh","variant:free","m","M(high)"]}]}}`)
	}
	if r := a.createKey([]byte(`{"id":"Antigravity","enabled":true,"scopes":[{"provider":"antigravity"}]}`)); r.StatusCode != 201 {
		t.Fatal(r.StatusCode)
	}
	r := a.antigravityModels()
	var data struct{ Models []discoveryModel }
	if json.Unmarshal(r.Body, &data) != nil || r.StatusCode != 200 || r.Headers.Get("Cache-Control") != "no-store" {
		t.Fatal(r.StatusCode)
	}
	var names []string
	for _, m := range data.Models {
		names = append(names, m.Name)
	}
	if !reflect.DeepEqual(names, []string{"models/gemini-4-neon-high", "models/M(high)", "models/gemini-4-carbon-high", "models/gemini-4-hydrogen-xhigh", "models/gemini-4-neon-xhigh", "models/m", "models/variant:free"}) {
		t.Fatal(names)
	}
	rows := []policy.AliasUsageEntry{{Alias: "m(high)"}}
	a.annotateDynamicUsage(policy.KeyConfig{Enabled: true, Scopes: []policy.KeyScope{{Provider: "antigravity"}}}, rows)
	if !rows[0].Dynamic || rows[0].TargetModel != "M(high)" {
		t.Fatal(rows)
	}
	for _, tc := range []struct {
		path, body string
		allowed    bool
	}{
		{"/v1beta/models/variant:free:generateContent", "{}", true},
		{"/v1beta/models/variant:free:generateContent", "not-json", false},
		{"/v1/responses", "", false}, {"/v1/images/edits", "multipart", false},
	} {
		r := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{Path: tc.path, Headers: h, Body: []byte(tc.body)})
		if r.Authenticated != tc.allowed || (!tc.allowed && r.DenyStatusCode != 403) {
			t.Fatal(tc.path, r)
		}
	}
}

func TestPatchRevision(t *testing.T) {
	a, _ := configureScopes(t, `[{"provider":"codex"}]`)
	rev := a.publicKeyFromConfig(a.store.Keys()[0]).Revision
	body := mustMarshal(map[string]any{"id": "team-a", "expected_revision": rev, "scopes": []any{}})
	if r := a.patchKey(body); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if r := a.patchKey(body); r.StatusCode != 409 {
		t.Fatal(r.StatusCode)
	}
	if r := a.patchKey([]byte(`{"id":"team-a","rpm":1}`)); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
}

func TestSameNameTargetGroup(t *testing.T) {
	for _, global := range []bool{false, true} {
		a, h := configureScopes(t, `[{"provider":"codex"}]`)
		if err := a.store.SetGlobalWeightedRoundRobin(global); err != nil {
			t.Fatal(err)
		}
		if err := a.store.UpsertAlias(policy.AliasMapping{Alias: "fast", Targets: []policy.AliasTarget{
			{Provider: "codex", TargetModel: "fast", Group: "team"},
			{Provider: "codex", TargetModel: "fast", Group: "free"},
			{Provider: "codex", TargetModel: "other", Group: "plus"},
		}}); err != nil {
			t.Fatal(err)
		}
		meta := map[string]any{"requested_model": "fast", "target_model": "fast", "target_provider": "codex", "group": "team"}
		req := SchedulerPickRequest{Model: "fast", Options: SchedulerPickOptions{Headers: h, Metadata: meta}, Candidates: []SchedulerAuthCandidate{
			{ID: "one", Provider: "codex", Attributes: map[string]string{"plan_type": "team"}},
			{ID: "two", Provider: "codex", Priority: 10, Attributes: map[string]string{"plan_type": "free"}},
			{ID: "three", Provider: "codex", Priority: 20, Attributes: map[string]string{"plan_type": "plus"}},
		}}
		if r := schedulerPickForTest(t, a, req); r.AuthID != "one" {
			t.Fatal(global, r)
		}
		req.Candidates = req.Candidates[1:]
		if r := dynamicCall[SchedulerPickResponse](t, a, MethodSchedulerPick, req); !r.Reject {
			t.Fatal(global, r)
		}
		delete(meta, "group")
		delete(meta, "target_model")
		if r := schedulerPickForTest(t, a, req); r.AuthID != "two" {
			t.Fatal(global, r)
		}
	}
}
