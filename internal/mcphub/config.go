package mcphub

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	AuthNone   = "none"
	AuthBearer = "bearer"
	AuthOAuth  = "oauth"
)

type OAuthState struct {
	ClientID     string    `json:"clientId,omitempty"`
	ClientSecret string    `json:"clientSecret,omitempty"`
	TokenURL     string    `json:"tokenUrl,omitempty"`
	AuthURL      string    `json:"authUrl,omitempty"`
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	TokenType    string    `json:"tokenType,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
}

func (s *OAuthState) clone() *OAuthState {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Scopes = slices.Clone(s.Scopes)
	return &cp
}

type Target struct {
	Name         string   `json:"name"`
	URL          string   `json:"url,omitempty"`
	Command      string   `json:"command,omitempty"`
	Args         []string `json:"args,omitempty"`
	Auth         string   `json:"auth,omitempty"`
	Tools        []string `json:"tools"`
	CatalogTools []string `json:"catalogTools,omitempty"`
	Enabled      bool     `json:"enabled"`
}

type MCPServiceInput struct {
	Name           string            `json:"name"`
	Previous       string            `json:"previous"`
	URL            string            `json:"url"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Auth           string            `json:"auth"`
	Token          string            `json:"token"`
	ClearToken     bool              `json:"clearToken,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	RemoveEnvKeys  []string          `json:"removeEnvKeys,omitempty"`
	Tools          []string          `json:"tools"`
	CatalogTools   []string          `json:"catalogTools,omitempty"`
	Enabled        bool              `json:"enabled"`
	OAuthSessionID string            `json:"oauthSessionId,omitempty"`
}

type savedTarget struct {
	Target
	Token string            `json:"token,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
	OAuth *OAuthState       `json:"oauth,omitempty"`
}

func (t savedTarget) clone() savedTarget {
	cp := t
	cp.Args = slices.Clone(t.Args)
	cp.Tools = slices.Clone(t.Tools)
	cp.CatalogTools = slices.Clone(t.CatalogTools)
	if t.Env != nil {
		cp.Env = maps.Clone(t.Env)
	}
	cp.OAuth = t.OAuth.clone()
	return cp
}

func normalizeAuth(auth, url, token string, oauth *OAuthState) string {
	if url == "" {
		return AuthNone
	}
	switch strings.ToLower(strings.TrimSpace(auth)) {
	case AuthBearer:
		return AuthBearer
	case AuthOAuth:
		return AuthOAuth
	case AuthNone:
		return AuthNone
	default:
		if oauth != nil && (oauth.AccessToken != "" || oauth.RefreshToken != "") {
			return AuthOAuth
		}
		if token != "" {
			return AuthBearer
		}
		return AuthNone
	}
}

func cleanEnv(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func envKeys(env map[string]string) []string {
	if len(env) == 0 {
		return []string{}
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func configPath(home string) string {
	return filepath.Join(home, "mcp-services.json")
}

func readTargets(home string) ([]savedTarget, error) {
	b, err := os.ReadFile(configPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	var targets []savedTarget
	if err := json.Unmarshal(b, &targets); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(targets))
	for i := range targets {
		t := &targets[i]
		if !validTargetName(t.Name) || seen[t.Name] {
			return nil, errors.New("invalid or duplicate MCP target name")
		}
		seen[t.Name] = true
		t.Auth = normalizeAuth(t.Auth, t.URL, t.Token, t.OAuth)
		t.Env = cleanEnv(t.Env)
		if t.Tools == nil {
			t.Tools = []string{}
		}
		if t.CatalogTools == nil {
			t.CatalogTools = []string{}
		}
	}
	return targets, nil
}

func writeTargets(home string, targets []savedTarget) error {
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	if targets == nil {
		targets = []savedTarget{}
	}
	b, err := json.MarshalIndent(targets, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(home, ".mcp-services-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, configPath(home)); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(configPath(home), 0600)
}
