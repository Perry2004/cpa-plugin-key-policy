package plugin

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestNativeModelDiscovery(t *testing.T) {
	a, headers := configureScopes(t, `[{"provider":"codex","auth_id":"ABC"}]`)
	if r := a.patchKey([]byte(`{"id":"team-a","allow_models_endpoint":true}`)); r.StatusCode != http.StatusOK {
		t.Fatal(string(r.Body))
	}
	for _, key := range []policy.KeyConfig{
		{ID: "B", Enabled: true, AllowModelsEndpoint: true, Scopes: []policy.KeyScope{{Provider: "codex", AuthID: "def"}}},
		{ID: "empty", Enabled: true, AllowModelsEndpoint: true, Scopes: []policy.KeyScope{{Provider: "absent"}}},
		{ID: "closed", Enabled: true, Scopes: []policy.KeyScope{{Provider: "codex"}}},
		{ID: "disabled", AllowModelsEndpoint: true},
	} {
		key.KeyHash = hashForTest(t, "fixture-"+key.ID)
		if err := a.store.UpsertKey(key, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path, format, list, id, payload string
		wantA, wantB                    []string
	}{
		{"/v1/models", "openai", "data", "id", `{"object":"list","sentinel":123,"data":[{"id":"fast","created":42},{"id":"unknown","created":7},{"id":"other","created":8},{"id":"base"},{"id":"base-high"},{"id":"gpt-image-2"}]}`, []string{"unknown", "base", "base-high", "gpt-image-2", "fast"}, []string{"other"}},
		{"/v1beta/models", "gemini", "models", "name", `{"sentinel":123,"models":[{"name":"models/fast","inputTokenLimit":42},{"name":"models/unknown","inputTokenLimit":7},{"name":"models/other","inputTokenLimit":8},{"name":"models/base"},{"name":"models/base-high"},{"name":"models/gpt-image-2"}]}`, []string{"models/unknown", "models/base", "models/base-high", "models/gpt-image-2"}, []string{"models/other"}},
	} {
		t.Run(tc.format, func(t *testing.T) {
			for _, k := range []struct {
				id   string
				want []string
			}{
				{"team-a", tc.wantA}, {"B", tc.wantB}, {"empty", []string{}},
				{"closed", []string{}}, {"disabled", []string{}}, {"deleted", []string{}},
			} {
				queryKey := "fixture-" + k.id
				if k.id == "team-a" {
					queryKey = policy.ExtractAPIKey(headers, nil)
				}
				auth := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{
					Method: "GET", Path: tc.path, Query: map[string][]string{"key": {queryKey}},
				})
				if want := k.id != "closed" && k.id != "disabled" && k.id != "deleted"; auth.Authenticated != want ||
					((k.id == "closed" || k.id == "disabled") && auth.DenyStatusCode != http.StatusForbidden) {
					t.Fatalf("auth %s: %+v", k.id, auth)
				}
				// The trusted identity wins over headers, even if the key disappeared after auth.
				resp := dynamicCall[ResponseInterceptResponse](t, a, MethodResponseInterceptAfter, ResponseInterceptRequest{
					Kind: "model_list", SourceFormat: tc.format, Body: []byte(tc.payload), RequestHeaders: headers,
					Metadata: map[string]any{"access_provider": "plugin:" + PluginID + ":" + PluginID,
						"caller_scope": policy.CallerScope(k.id), "frontend_auth_metadata": map[string]string{"provider": PluginID, "key_id": k.id}},
				})
				var body map[string]json.RawMessage
				var rows []map[string]json.RawMessage
				if json.Unmarshal(resp.Body, &body) != nil || json.Unmarshal(body[tc.list], &rows) != nil || rows == nil {
					t.Fatalf("invalid catalog for %s: %s", k.id, resp.Body)
				}
				ids := make([]string, len(rows))
				for i, row := range rows {
					_ = json.Unmarshal(row[tc.id], &ids[i])
				}
				if !reflect.DeepEqual(ids, k.want) || string(body["sentinel"]) != "123" || resp.Headers.Get("Cache-Control") != "no-store" {
					t.Fatalf("catalog for %s: got %s, want IDs %v", k.id, resp.Body, k.want)
				}
				field := "created"
				if tc.format == "gemini" {
					field = "inputTokenLimit"
				}
				if k.id == "team-a" && (string(rows[0][field]) != "7" || string(rows[len(rows)-1][field]) == "42") {
					t.Fatalf("missing native metadata or leaked shadowed metadata: %s", resp.Body)
				}
			}
		})
	}
}

func TestDiscoveryDoesNotChangeInferenceOrPermitGeminiDetailBypass(t *testing.T) {
	a, headers := configureScopes(t, `[{"provider":"codex","auth_id":"ABC"}]`)
	for _, enabled := range []bool{false, true} {
		if enabled {
			if r := a.patchKey([]byte(`{"id":"team-a","allow_models_endpoint":true}`)); r.StatusCode != http.StatusOK {
				t.Fatal(string(r.Body))
			}
		}
		for _, tc := range []struct {
			method, path string
			want         bool
		}{
			{"POST", "/v1beta/models/unknown:generateContent", true},
			{"GET", "/v1/models/fast", enabled}, // CPA selects details from the filtered list.
			{"GET", "/v1beta/models/unknown", enabled},
			{"GET", "/v1beta/models/base", enabled},
			{"GET", "/v1beta/models/gpt-image-2", enabled},
			{"GET", "/v1beta/models/models/unknown", false},
			{"GET", "/v1beta/models/other", false},
			{"GET", "/v1beta/models/fast", false},
		} {
			resp := dynamicCall[FrontendAuthResponse](t, a, MethodFrontendAuthAuthenticate, FrontendAuthRequest{
				Method: tc.method, Path: tc.path, Headers: headers, Query: map[string][]string{"model": {"unknown"}},
			})
			if resp.Authenticated != tc.want {
				t.Fatalf("%s %s with discovery=%v: %+v", tc.method, tc.path, enabled, resp)
			}
		}
	}
}

func TestModelListCallerIdentity(t *testing.T) {
	a, headers := configureScopes(t, `[{"provider":"codex","auth_id":"ABC"}]`)
	if r := a.patchKey([]byte(`{"id":"team-a","allow_models_endpoint":true}`)); r.StatusCode != http.StatusOK {
		t.Fatal(string(r.Body))
	}
	const provider = "plugin:" + PluginID + ":" + PluginID
	const catalog = `{"data":[{"id":"unknown"},{"id":"other"}],"first_id":"other","last_id":"other"}`
	for _, tc := range []struct {
		name, provider, id, caller string
		headers                    http.Header
		want                       string
	}{
		{"scope only", provider, "", "team-a", nil, "filtered"},
		{"credential only", "", "", "", headers, "filtered"},
		{"missing", provider, "", "", nil, "empty"},
		{"no metadata", "", "", "", nil, "empty"},
		{"stale scope", "", "", "deleted", headers, "empty"},
		{"identity conflict", provider, "team-a", "deleted", nil, "empty"},
		{"provider conflict", "other", "team-a", "", nil, "empty"},
		{"foreign provider with policy scope", "other", "", "team-a", nil, "empty"},
		{"different provider", "other", "", "", headers, "unmanaged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]any{"access_provider": tc.provider}
			if tc.id != "" {
				meta["frontend_auth_metadata"] = map[string]string{"provider": PluginID, "key_id": tc.id}
			}
			if tc.caller != "" {
				meta["caller_scope"] = policy.CallerScope(tc.caller)
			}
			resp := dynamicCall[ResponseInterceptResponse](t, a, MethodResponseInterceptAfter, ResponseInterceptRequest{
				Kind: "model_list", SourceFormat: "claude", Body: []byte(catalog), Metadata: meta, RequestHeaders: tc.headers,
			})
			if tc.want == "unmanaged" {
				if len(resp.Body) != 0 {
					t.Fatal(string(resp.Body))
				}
				return
			}
			var got struct {
				Data  []struct{ ID string }
				First string `json:"first_id"`
				Last  string `json:"last_id"`
			}
			if err := json.Unmarshal(resp.Body, &got); err != nil {
				t.Fatal(err)
			}
			if tc.want == "empty" {
				if got.Data == nil || len(got.Data) != 0 || got.First != "" || got.Last != "" {
					t.Fatal(string(resp.Body))
				}
			} else if len(got.Data) != 2 || got.Data[0].ID != "unknown" || got.Data[1].ID != "fast" || got.First != "unknown" || got.Last != "fast" {
				t.Fatal(string(resp.Body))
			}
		})
	}
}
