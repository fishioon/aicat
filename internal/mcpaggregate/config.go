package mcpaggregate

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/fishioon/aicat/internal/config"
	"gopkg.in/yaml.v3"
)

const ID = "mcp"

type Target struct {
	Name    string   `json:"name" yaml:"name"`
	URL     string   `json:"url" yaml:"url,omitempty"`
	Command string   `json:"command" yaml:"command,omitempty"`
	Args    []string `json:"args" yaml:"args,omitempty"`
	Tools   []string `json:"tools" yaml:"tools"`
	Enabled bool     `json:"enabled" yaml:"enabled"`
}

type MCPServiceInput struct {
	Name     string   `json:"name"`
	Previous string   `json:"previous"`
	URL      string   `json:"url"`
	Command  string   `json:"command"`
	Args     []string `json:"args"`
	Tools    []string `json:"tools"`
	Enabled  bool     `json:"enabled"`
	Token    string   `json:"token"`
}

func (in MCPServiceInput) target() Target {
	return Target{Name: in.Name, URL: in.URL, Command: in.Command, Args: in.Args, Tools: in.Tools, Enabled: in.Enabled}
}

type savedTarget struct {
	Target     `yaml:",inline"`
	Credential string `yaml:"credential,omitempty"`
}

func readTargets(home string) ([]savedTarget, error) {
	section, err := config.ReadExtension(home, ID)
	if err != nil {
		return nil, err
	}
	if section["targets"] == nil {
		return nil, nil
	}
	b, err := yaml.Marshal(section["targets"])
	if err != nil {
		return nil, err
	}
	var targets []savedTarget
	if err = yaml.Unmarshal(b, &targets); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !validTargetName(t.Name) || seen[t.Name] {
			return nil, errors.New("invalid or duplicate MCP target name")
		}
		seen[t.Name] = true
	}
	return targets, nil
}

func writeTargets(home string, targets []savedTarget) error {
	b, err := yaml.Marshal(targets)
	if err != nil {
		return err
	}
	var values []any
	if err = yaml.Unmarshal(b, &values); err != nil {
		return err
	}
	return config.UpdateExtension(home, ID, map[string]any{"targets": values}, nil)
}

func readToken(home, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if filepath.Base(ref) != ref || ref == "." || ref == ".." {
		return "", errors.New("invalid MCP credential reference")
	}
	b, err := os.ReadFile(filepath.Join(home, "mcp-credentials", ref))
	return string(b), err
}

func storeToken(home, token string) (string, error) {
	dir := filepath.Join(home, "mcp-credentials")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "token-")
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(token)
	err = errors.Join(writeErr, f.Close())
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return filepath.Base(f.Name()), nil
}

func removeToken(home, ref string) {
	if ref != "" && filepath.Base(ref) == ref {
		_ = os.Remove(filepath.Join(home, "mcp-credentials", ref))
	}
}
