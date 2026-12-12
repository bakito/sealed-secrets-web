package config

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// callerGroups returns the caller's groups: from the claim of the forwarded token if a token header is configured,
// otherwise from the groups header.
func (c *Config) callerGroups(h http.Header) []string {
	if c.GroupsTokenHeader == "" {
		return SplitGroups(h.Get(c.GroupsHeader))
	}
	return tokenGroups(h.Get(c.GroupsTokenHeader), c.GroupsClaim)
}

// tokenGroups reads a groups claim (JSON array of strings or comma separated string) from a JWT payload.
// shortcut: the signature is NOT verified (the auth proxy in front is trusted), and nested claims are not supported;
// verify via OIDC/JWKS if the app must ever be reachable without the proxy.
func tokenGroups(value, claim string) []string {
	value = strings.TrimSpace(value)
	if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
		value = strings.TrimSpace(value[7:])
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	switch v := claims[claim].(type) {
	case string:
		return SplitGroups(v)
	case []any:
		var groups []string
		for _, e := range v {
			if g, ok := e.(string); ok && g != "" {
				groups = append(groups, g)
			}
		}
		return groups
	}
	return nil
}
