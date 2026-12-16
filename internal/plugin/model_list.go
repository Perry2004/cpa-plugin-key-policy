package plugin

import (
	"encoding/json"
	"net/http"
	"strings"

	"cpa-key-policy/internal/policy"
)

func (a *App) allowGeminiModelDetail(keyID, path string) bool {
	id, detail := strings.CutPrefix(path, "/v1beta/models/")
	if !detail || id == "" {
		return true
	}
	key := a.store.CallerKey(policy.CallerScope(keyID))
	if key == nil || !key.Enabled || !key.AllowModelsEndpoint || len(key.Scopes) == 0 || strings.HasPrefix(id, "models/") {
		return false
	}
	if _, explicit := key.ModelForAlias(id); explicit {
		return false
	}
	return a.inventory.get(false).Models(key.Scopes)[id] != ""
}

func (a *App) modelListKey(req ResponseInterceptRequest) (key *policy.KeyConfig, managed bool) {
	auth, _ := req.Metadata["frontend_auth_metadata"].(map[string]any)
	provider, _ := req.Metadata["access_provider"].(string)
	caller, _ := req.Metadata["caller_scope"].(string)
	frontend, _ := auth["provider"].(string)
	// Leave other providers alone unless trusted policy identity conflicts.
	if provider != "" && provider != "plugin:"+PluginID+":"+PluginID {
		return nil, frontend == PluginID || (caller != "" && a.store.CallerKey(caller) != nil)
	}
	if frontend != "" && frontend != PluginID {
		return nil, true
	}
	if id, _ := auth["key_id"].(string); id != "" {
		// The host's authenticated identity wins over untrusted request headers.
		scope := policy.CallerScope(id)
		if caller != "" && caller != scope {
			return nil, true
		}
		return a.store.CallerKey(scope), true
	}
	key, conflict := a.requestKey(req.RequestHeaders, nil, req.Metadata)
	if conflict || (caller != "" && key != nil && caller != policy.CallerScope(key.ID)) {
		return nil, true
	}
	return key, true // Missing or conflicting credentials yield an empty list.
}

func (a *App) filterModelList(req ResponseInterceptRequest) ResponseInterceptResponse {
	key, managed := a.modelListKey(req)
	if !managed {
		return ResponseInterceptResponse{}
	}
	gemini := req.SourceFormat == "gemini"
	list, identifier := "data", "id"
	var body map[string]json.RawMessage
	_ = json.Unmarshal(req.Body, &body)
	if body == nil {
		body = make(map[string]json.RawMessage)
	}
	if gemini {
		list, identifier = "models", "name"
	} else if body["data"] == nil && body["models"] != nil {
		list, identifier = "models", "slug"
	}
	var rows []json.RawMessage
	_ = json.Unmarshal(body[list], &rows)
	var native map[string]string
	var aliases []string
	shadowed := make(map[string]bool)
	if key != nil && key.Enabled && key.AllowModelsEndpoint && a.store.Enabled() {
		if len(key.Scopes) > 0 {
			native = a.inventory.get(false).Models(key.Scopes)
		}
		// Gemini detail bypasses this hook, so only advertise native rows there.
		// OpenAI detail is selected by CPA from the final filtered catalog.
		for _, rule := range key.Models {
			name := strings.ToLower(rule.Alias)
			if !gemini && !shadowed[name] {
				aliases = append(aliases, rule.Alias)
			}
			shadowed[name] = true
		}
	}
	out := make([]json.RawMessage, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		var fields map[string]json.RawMessage
		if json.Unmarshal(row, &fields) != nil {
			continue
		}
		var id string
		_ = json.Unmarshal(fields[identifier], &id)
		if gemini {
			id = strings.TrimPrefix(id, "models/")
		}
		if native[id] == "" || shadowed[strings.ToLower(id)] {
			continue
		}
		out = append(out, row)
		ids = append(ids, id)
	}

	// An explicit alias can shadow an unrelated native model. Do not reuse
	// that row's metadata or advertise a target name instead of the alias.
	for _, id := range aliases {
		var row any
		switch {
		case identifier == "slug":
			row = map[string]string{"slug": id, "display_name": id}
		case req.SourceFormat == "claude":
			row = map[string]string{"id": id, "type": "model", "display_name": id}
		default:
			row = map[string]string{"id": id, "object": "model"}
		}
		raw, _ := json.Marshal(row)
		out = append(out, raw)
		ids = append(ids, id)
	}
	delete(body, "data")
	delete(body, "models")
	body[list], _ = json.Marshal(out)
	// Anthropic catalogs carry their boundary IDs alongside the list.
	first, last := "", ""
	if len(ids) > 0 {
		first, last = ids[0], ids[len(ids)-1]
	}
	for field, id := range map[string]string{"first_id": first, "last_id": last} {
		if _, exists := body[field]; exists {
			body[field], _ = json.Marshal(id)
		}
	}
	filtered, _ := json.Marshal(body)
	return ResponseInterceptResponse{Body: filtered, Headers: http.Header{"Cache-Control": {"no-store"}}}
}
