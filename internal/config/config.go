package config

import (
	"fmt"
	"github.com/fishioon/aicat/internal/traffic"
	"gopkg.in/yaml.v3"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var validMCPServerName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

type MCPServer struct {
	URL         string `yaml:"url"`
	TokenEnv    string `yaml:"tokenEnv,omitempty"`
	TokenFile   string `yaml:"tokenFile,omitempty"`
	RoomHeaders bool   `yaml:"roomHeaders,omitempty"`
	WeComUpload bool   `yaml:"wecomUpload,omitempty"`
	UploadURL   string `yaml:"uploadURL,omitempty"`
}

type WeComUpload struct {
	TokenURL  string
	TokenEnv  string
	TokenFile string
	UploadURL string
}

func (s MCPServer) Validate(name string) error {
	if !validMCPServerName.MatchString(name) || name == "aicat" {
		return fmt.Errorf("messageExecution.mcpServers.%s 名称无效", name)
	}
	if err := validateHTTPURL("messageExecution.mcpServers."+name+".url", s.URL); err != nil {
		return err
	}
	if s.UploadURL != "" {
		if err := validateHTTPURL("messageExecution.mcpServers."+name+".uploadURL", s.UploadURL); err != nil {
			return err
		}
	}
	hasEnv := strings.TrimSpace(s.TokenEnv) != ""
	hasFile := strings.TrimSpace(s.TokenFile) != ""
	if hasEnv && hasFile {
		return fmt.Errorf("messageExecution.mcpServers.%s 不能同时配置 tokenEnv 和 tokenFile", name)
	}
	if s.WeComUpload && !hasEnv && !hasFile {
		return fmt.Errorf("messageExecution.mcpServers.%s 启用 wecomUpload 时需要配置 tokenEnv 或 tokenFile", name)
	}
	return nil
}

func validateHTTPURL(field, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s 需要是有效的 http 或 https URL", field)
	}
	return nil
}

type MessageExecution struct {
	ACPAgents         map[string]ACPCommand `yaml:"acpAgents,omitempty"`
	CodexBinary       string                `yaml:"codexBinary,omitempty"`
	TriggerMaxAge     string                `yaml:"triggerMaxAge,omitempty"`
	RoomHeaderServers []string              `yaml:"roomHeaderServers,omitempty"`
	MCPServers        map[string]MCPServer  `yaml:"mcpServers,omitempty"`
}

type Config struct {
	MessageExecution MessageExecution    `yaml:"messageExecution,omitempty"`
	RoomDefaults     RoomDefaults        `yaml:"roomDefaults"`
	Schedules        map[string]Schedule `yaml:"schedules,omitempty"`
	UI               Preferences         `yaml:"ui"`
	Navigation       struct {
		Pinned []string `yaml:"pinned"`
	} `yaml:"navigation"`
	SystemProxy struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"systemProxy"`
	Extensions map[string]Extension `yaml:"extensions"`
	Gateway    struct {
		Addr              string       `yaml:"addr"`
		InterceptHosts    []string     `yaml:"interceptHosts"`
		BufferedBodyLimit int64        `yaml:"bufferedBodyLimit"`
		PublicFiles       *PublicFiles `yaml:"publicFiles,omitempty"`
	} `yaml:"gateway"`
	Traffic struct {
		// Recording sets the initial capture state; UI toggles are session-only.
		Recording         bool     `yaml:"recording"`
		PinnedDomains     []string `yaml:"pinnedDomains,omitempty"`
		MaxRecords        int      `yaml:"maxRecords"`
		MaxBodyBytes      int64    `yaml:"maxBodyBytes"`
		MaxTotalBodyBytes int64    `yaml:"maxTotalBodyBytes"`
	} `yaml:"traffic"`
}

type PublicFiles struct {
	Directory string `yaml:"directory"`
}

// Extension is an extension's section in aicat.yaml.
type Extension struct {
	// Enabled is off by default except for the traffic extension.
	Enabled bool           `yaml:"enabled"`
	Values  map[string]any `yaml:",inline"`
}

func (c Config) ExtensionEnabled(id string) bool { return c.Extensions[id].Enabled }

func Load(home string) (Config, error) {
	var c Config
	c.UI = Preferences{Language: "system", Theme: "system"}
	c.Navigation.Pinned = []string{"traffic"}
	c.Extensions = map[string]Extension{"traffic": {Enabled: true}}
	c.RoomDefaults = DefaultRoomDefaults()
	c.Gateway.Addr = "127.0.0.1:9981"
	c.Gateway.BufferedBodyLimit = 1 << 20
	c.Traffic.MaxRecords = 2000
	c.Traffic.MaxBodyBytes = 256 << 10
	c.Traffic.MaxTotalBodyBytes = 64 << 20
	if err := os.MkdirAll(home, 0700); err != nil {
		return c, err
	}
	path := filepath.Join(home, "aicat.yaml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data, err = yaml.Marshal(c)
		if err == nil {
			err = os.WriteFile(path, data, 0600)
		}
	} else if err == nil {
		err = yaml.Unmarshal(data, &c)
	}
	if err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	var legacy struct {
		Rewrite struct {
			Enabled bool        `yaml:"enabled"`
			Rules   []yaml.Node `yaml:"rules"`
		} `yaml:"rewrite"`
	}
	if err := yaml.Unmarshal(data, &legacy); err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	if legacy.Rewrite.Enabled || len(legacy.Rewrite.Rules) > 0 {
		return c, fmt.Errorf("%s: script rewrite is no longer supported; remove the rewrite settings before starting", path)
	}
	if _, ok := c.Extensions["traffic"]; !ok {
		if c.Extensions == nil {
			c.Extensions = map[string]Extension{}
		}
		c.Extensions["traffic"] = Extension{Enabled: true}
	}
	if err := c.UI.Validate(); err != nil {
		return c, err
	}
	if err := c.RoomDefaults.Validate(); err != nil {
		return c, err
	}
	if _, err := c.TriggerMaxAge(); err != nil {
		return c, err
	}
	if err := c.validateMessageAgents(); err != nil {
		return c, err
	}
	if err := c.validateMCPServers(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Config) validateMCPServers() error {
	wecomUploadCount := 0
	for name, server := range c.MessageExecution.MCPServers {
		if err := server.Validate(name); err != nil {
			return err
		}
		if server.WeComUpload {
			wecomUploadCount++
		}
	}
	if wecomUploadCount > 1 {
		return fmt.Errorf("messageExecution.mcpServers 最多只能有一个服务启用 wecomUpload")
	}
	return nil
}

func (c Config) RoomHeaderServerNames() []string {
	seen := map[string]struct{}{"aicat": {}}
	names := []string{"aicat"}
	for _, s := range c.MessageExecution.RoomHeaderServers {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			names = append(names, s)
		}
	}
	keys := make([]string, 0, len(c.MessageExecution.MCPServers))
	for name, server := range c.MessageExecution.MCPServers {
		if server.RoomHeaders {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	for _, name := range keys {
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	return names
}

func (c Config) WeComUploadConfig() *WeComUpload {
	for _, server := range c.MessageExecution.MCPServers {
		if !server.WeComUpload {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(server.URL))
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil
		}
		tokenURL := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/v1/assistant/wecom-token"}).String()
		return &WeComUpload{
			TokenURL:  tokenURL,
			TokenEnv:  strings.TrimSpace(server.TokenEnv),
			TokenFile: strings.TrimSpace(server.TokenFile),
			UploadURL: strings.TrimSpace(server.UploadURL),
		}
	}
	return nil
}

func (c Config) TriggerMaxAge() (time.Duration, error) {
	if c.MessageExecution.TriggerMaxAge == "" {
		return 10 * time.Minute, nil
	}
	age, err := time.ParseDuration(c.MessageExecution.TriggerMaxAge)
	if err != nil || age <= 0 {
		return 0, fmt.Errorf("messageExecution.triggerMaxAge 需要是正的时长，例如 10m 或 1h")
	}
	return age, nil
}
func (c Config) TrafficOptions() traffic.Options {
	return traffic.Options{MaxRecords: c.Traffic.MaxRecords, MaxBodyBytes: c.Traffic.MaxBodyBytes, MaxTotalBodyBytes: c.Traffic.MaxTotalBodyBytes}
}

// Host canonicalizes one exact hostname/IP, removing the CONNECT port.
func Host(authority string) string {
	authority = strings.TrimSpace(authority)
	if host, _, err := net.SplitHostPort(authority); err == nil {
		authority = host
	} else if strings.HasPrefix(authority, "[") && strings.HasSuffix(authority, "]") {
		authority = authority[1 : len(authority)-1]
	}
	if ip := net.ParseIP(authority); ip != nil {
		return ip.String()
	}
	return strings.TrimSuffix(strings.ToLower(authority), ".")
}
