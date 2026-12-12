package plugin

import (
	"net/http"
	"strings"

	"cpa-key-policy/internal/policy"
)

func (a *App) requestKey(headers http.Header, query map[string][]string, meta map[string]any) (*policy.KeyConfig, bool) {
	if !a.store.Enabled() {
		return nil, false
	}
	key := a.store.FindByAPIKey(policy.ExtractAPIKey(headers, query))
	caller, _ := meta["caller_scope"].(string)
	if caller == "" {
		return key, false
	}
	correlated := a.store.CallerKey(caller)
	if key != nil && correlated != nil && correlated.ID != key.ID {
		return nil, true
	}
	if key == nil {
		return correlated, false
	}
	return key, false
}

func rejectPick() ([]byte, error) {
	return OKEnvelope(SchedulerPickResponse{
		Handled: true, Reject: true, RejectCode: "policy_denied",
		RejectReason: "Model unavailable for this key", RejectHTTPStatus: http.StatusForbidden,
	})
}

type candidateFilter func(SchedulerAuthCandidate) bool

func (a *App) authorizedCandidates(key *policy.KeyConfig, req SchedulerPickRequest) candidateFilter {
	if key == nil {
		return nil
	}
	requested, _ := req.Options.Metadata["requested_model"].(string)
	if requested == "" {
		requested = req.Model
	}
	scoped := len(key.Scopes) > 0
	// An explicit alias never falls back to dynamic grants, even on a retry.
	// Recover the eligible rules from the original name and routed model rather
	// than consuming another round-robin pick.
	_, explicit := key.ModelForAlias(requested)
	var rules []policy.ModelRule
	pinned := false
	selectedModel, _ := req.Options.Metadata["target_model"].(string)
	selectedProvider, _ := req.Options.Metadata["target_provider"].(string)
	selectedGroup := schedulerGroupFromMetadata(req.Options.Metadata)
	for _, rule := range key.Models {
		if explicit && !strings.EqualFold(rule.Alias, requested) {
			continue
		}
		if !explicit && (scoped || req.Options.Metadata["requested_model"] != nil) {
			continue
		}
		targetMatch := req.Model == policy.ModelBase(rule.TargetModel) || req.Model == rule.TargetModel
		if rule.Group != "" && (explicit || targetMatch) {
			pinned = true
		}
		// The routed model may itself be an alias. In that case matching the
		// original request alone would include unrelated sibling targets.
		if explicit && selectedModel != "" {
			if rule.TargetModel != selectedModel {
				continue
			}
			if req.Model != requested && !targetMatch {
				continue
			}
		} else if !targetMatch {
			continue
		}
		if explicit && selectedProvider != "" && !strings.EqualFold(rule.Provider, selectedProvider) {
			continue
		}
		if explicit && selectedGroup != "" && !strings.EqualFold(rule.Group, selectedGroup) {
			continue
		}
		rules = append(rules, rule)
	}
	if !scoped && !pinned {
		return nil
	}
	if explicit || !scoped {
		providers := append([]string{}, req.Providers...)
		if req.Provider != "" {
			providers = append(providers, req.Provider)
		}
		if len(providers) == 0 {
			for _, c := range req.Candidates {
				providers = append(providers, c.Provider)
			}
		}
		return func(c SchedulerAuthCandidate) bool {
			for _, rule := range rules {
				if strings.EqualFold(c.Provider, resolveProviderKey(rule.Provider, providers)) &&
					(rule.Group == "" || a.candidateMatchesGroup(c, rule.Group)) {
					return true
				}
			}
			return false
		}
	}
	r, ok := a.resolve(key.Scopes, requested)
	if !ok || (req.Model != r.Model && req.Model != policy.ModelBase(r.Model)) {
		return func(SchedulerAuthCandidate) bool { return false }
	}
	return func(c SchedulerAuthCandidate) bool {
		return strings.EqualFold(c.Provider, r.Provider) && len(r.Grants[c.ID]) > 0
	}
}
