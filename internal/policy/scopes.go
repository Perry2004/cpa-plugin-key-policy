package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"gopkg.in/yaml.v3"
)

// A scope is a union member. An absent selector grants the whole provider,
// so a malformed selector must never decode as an absent one.
type KeyScope struct {
	Provider string `json:"provider" yaml:"provider"`
	AuthID   string `json:"auth_id,omitempty" yaml:"auth_id,omitempty"`
}

var errScope = errors.New("scope requires a provider and optional non-empty auth_id, without wildcards")

func (s *KeyScope) normalize() error {
	s.Provider = strings.ToLower(strings.TrimSpace(s.Provider))
	if s.Provider == "" || (s.AuthID != "" && strings.TrimSpace(s.AuthID) == "") ||
		strings.ContainsAny(s.Provider+s.AuthID, "*?\x00\r\n") {
		return errScope
	}
	return nil
}

func normalizeScopes(scopes []KeyScope) ([]KeyScope, error) {
	var out []KeyScope
	seen := make(map[KeyScope]bool)
	for _, s := range scopes {
		if err := s.normalize(); err != nil {
			return nil, err
		}
		if !seen[s] {
			out = append(out, s)
			seen[s] = true
		}
	}
	return out, nil
}

func (s *KeyScope) field(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return errScope
	}
	var dest *string
	switch name {
	case "provider":
		dest = &s.Provider
	case "auth_id":
		dest = &s.AuthID
	default:
		return errScope
	}
	if *dest != "" {
		return errScope
	}
	*dest = value
	return nil
}

func (s *KeyScope) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errScope
	}
	*s = KeyScope{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return errScope
		}
		name, ok := t.(string)
		var v string
		if !ok || d.Decode(&v) != nil || s.field(name, v) != nil {
			return errScope
		}
	}
	return s.normalize()
}

func (s *KeyScope) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return errScope
	}
	*s = KeyScope{}
	for i := 0; i < len(n.Content); i += 2 {
		v := n.Content[i+1]
		if v.ShortTag() != "!!str" || s.field(n.Content[i].Value, v.Value) != nil {
			return errScope
		}
	}
	return s.normalize()
}

// DecodeScopes distinguishes omission from an explicit [] in management PATCH.
func DecodeScopes(raw json.RawMessage) ([]KeyScope, error) {
	if raw == nil {
		return nil, nil
	}
	var scopes []KeyScope
	if err := json.Unmarshal(raw, &scopes); err != nil || scopes == nil {
		return nil, errScope
	}
	return scopes, nil
}
