package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/traffic"
	"golang.org/x/net/idna"
	"gopkg.in/yaml.v3"
)

const DefaultMessageAgent = "codex"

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
	TokenURL, TokenEnv, TokenFile, UploadURL string
}

type ACPCommand struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args,omitempty"`
}

type MessageAgent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var messageAgents = []struct {
	MessageAgent
	ACPCommand
}{
	{MessageAgent{DefaultMessageAgent, "Codex"}, ACPCommand{}},
	{MessageAgent{"claude", "Claude Code"}, ACPCommand{"claude-agent-acp", nil}},
	{MessageAgent{"gemini", "Gemini CLI"}, ACPCommand{"gemini", []string{"--acp"}}},
	{MessageAgent{"dsh", "DeepSeek Harness"}, ACPCommand{"dsh", []string{"acp"}}},
}

type MessageExecution struct {
	CodexMirror       bool                  `yaml:"codexMirror,omitempty"`
	ACPAgents         map[string]ACPCommand `yaml:"acpAgents,omitempty"`
	CodexBinary       string                `yaml:"codexBinary,omitempty"`
	TriggerMaxAge     string                `yaml:"triggerMaxAge,omitempty"`
	RoomHeaderServers []string              `yaml:"roomHeaderServers,omitempty"`
	MCPServers        map[string]MCPServer  `yaml:"mcpServers,omitempty"`
}

type Preferences struct {
	Language string `yaml:"language" json:"language"`
	Theme    string `yaml:"theme" json:"theme"`
}

func (p Preferences) Validate() error {
	if !slices.Contains([]string{"system", "zh-Hans", "en"}, p.Language) {
		return fmt.Errorf("ui.language must be system, zh-Hans, or en")
	}
	if !slices.Contains([]string{"system", "light", "dark"}, p.Theme) {
		return fmt.Errorf("ui.theme must be system, light, or dark")
	}
	return nil
}

type PublicFiles struct {
	Directory string `yaml:"directory"`
}

type Extension struct {
	Enabled bool           `yaml:"enabled"`
	Values  map[string]any `yaml:",inline"`
}

type Config struct {
	MessageExecution MessageExecution    `yaml:"messageExecution,omitempty"`
	RoomDefaults     RoomDefaults        `yaml:"roomDefaults"`
	Schedules        map[string]Schedule `yaml:"schedules,omitempty"`
	UI               Preferences         `yaml:"ui"`
	SystemProxy      struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"systemProxy"`
	Extensions map[string]Extension `yaml:"extensions"`
	MCP        struct {
		Targets yaml.Node `yaml:"targets,omitempty"`
	} `yaml:"mcp,omitempty"`
	Gateway struct {
		Addr              string       `yaml:"addr"`
		InterceptHosts    []string     `yaml:"interceptHosts"`
		BufferedBodyLimit int64        `yaml:"bufferedBodyLimit"`
		PublicFiles       *PublicFiles `yaml:"publicFiles,omitempty"`
	} `yaml:"gateway"`
	Traffic struct {
		Recording         bool     `yaml:"recording"`
		PinnedDomains     []string `yaml:"pinnedDomains,omitempty"`
		MaxRecords        int      `yaml:"maxRecords"`
		MaxBodyBytes      int64    `yaml:"maxBodyBytes"`
		MaxTotalBodyBytes int64    `yaml:"maxTotalBodyBytes"`
	} `yaml:"traffic"`
}

func Load(home string) (Config, error) {
	var c Config
	c.UI = Preferences{Language: "system", Theme: "system"}
	c.Extensions = map[string]Extension{"traffic": {Enabled: true}}
	c.RoomDefaults = defaultRoomDefaults()
	c.Gateway.Addr, c.Gateway.BufferedBodyLimit = "127.0.0.1:9981", 1<<20
	c.Traffic.MaxRecords, c.Traffic.MaxBodyBytes, c.Traffic.MaxTotalBodyBytes = 2000, 256<<10, 64<<20
	if err := os.MkdirAll(home, 0700); err != nil {
		return c, err
	}
	path := filepath.Join(home, "aicat.yaml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if data, err = yaml.Marshal(c); err == nil {
			err = os.WriteFile(path, data, 0600)
		}
	} else if err == nil {
		err = yaml.Unmarshal(data, &c)
	}
	if err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	if _, ok := c.Extensions["traffic"]; !ok {
		if c.Extensions == nil {
			c.Extensions = map[string]Extension{}
		}
		c.Extensions["traffic"] = Extension{Enabled: true}
	}
	for _, err := range []error{c.UI.Validate(), c.RoomDefaults.Validate(), c.validateMessageAgents(), c.validateMCPServers()} {
		if err != nil {
			return c, err
		}
	}
	if _, err := c.TriggerMaxAge(); err != nil {
		return c, err
	}
	return c, nil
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
	hasEnv, hasFile := strings.TrimSpace(s.TokenEnv) != "", strings.TrimSpace(s.TokenFile) != ""
	if hasEnv && hasFile {
		return fmt.Errorf("messageExecution.mcpServers.%s 不能同时配置 tokenEnv 和 tokenFile", name)
	}
	if s.WeComUpload && !hasEnv && !hasFile {
		return fmt.Errorf("messageExecution.mcpServers.%s 启用 wecomUpload 时需要配置 tokenEnv 或 tokenFile", name)
	}
	return nil
}

func validateHTTPURL(field, raw string) error {
	if u, err := url.Parse(strings.TrimSpace(raw)); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s 需要是有效的 http 或 https URL", field)
	}
	return nil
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

func (c Config) validateMessageAgents() error {
	for id, cmd := range c.MessageExecution.ACPAgents {
		if !validMCPServerName.MatchString(id) || id == DefaultMessageAgent || strings.TrimSpace(cmd.Command) == "" || strings.ContainsRune(cmd.Command, 0) {
			return fmt.Errorf("messageExecution.acpAgents.%s 配置无效", id)
		}
	}
	if id := c.RoomDefaults.Settings().Agent; id != DefaultMessageAgent {
		_, err := c.MessageExecution.ACPCommand(id)
		return err
	}
	return nil
}

func (c MessageExecution) Agents() []MessageAgent {
	result := make([]MessageAgent, 0, len(messageAgents)+len(c.ACPAgents))
	for _, a := range messageAgents {
		result = append(result, a.MessageAgent)
	}
	var extra []string
	for id := range c.ACPAgents {
		if !slices.ContainsFunc(result, func(a MessageAgent) bool { return a.ID == id }) {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		result = append(result, MessageAgent{id, id})
	}
	return result
}

func (c MessageExecution) ACPCommand(id string) (ACPCommand, error) {
	if cmd, ok := c.ACPAgents[id]; ok {
		return cmd, nil
	}
	for _, a := range messageAgents {
		if a.ID == id && a.Command != "" {
			return a.ACPCommand, nil
		}
	}
	return ACPCommand{}, fmt.Errorf("未知消息 Agent %q", id)
}

func (c Config) RoomHeaderServerNames() []string {
	names := []string{"aicat"}
	var extra []string
	for name, server := range c.MessageExecution.MCPServers {
		if server.RoomHeaders {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, s := range append(slices.Clone(c.MessageExecution.RoomHeaderServers), extra...) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(names, s) {
			names = append(names, s)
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
		return &WeComUpload{
			TokenURL:  (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/v1/assistant/wecom-token"}).String(),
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

func InterceptHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	rawIP := host
	if strings.HasPrefix(rawIP, "[") && strings.HasSuffix(rawIP, "]") {
		rawIP = rawIP[1 : len(rawIP)-1]
	}
	if ip := net.ParseIP(rawIP); ip != nil {
		return ip.String(), nil
	}
	prefix := ""
	if strings.HasPrefix(host, "*.") {
		prefix, host = "*.", host[2:]
	}
	if strings.Contains(host, "*") || prefix != "" && (strings.Trim(host, ".") == "" || net.ParseIP(host) != nil) {
		return "", fmt.Errorf("通配符只支持 *.example.com 这一种写法，匹配所有子域名")
	}
	if strings.ContainsAny(host, ":/\\?#@ \t\n") {
		return "", fmt.Errorf("只填写域名或 IP，不含协议、端口或路径")
	}
	host, err := idna.Lookup.ToASCII(strings.ToLower(strings.TrimSuffix(host, ".")))
	if err != nil || len(host) == 0 || len(host) > 253 {
		return "", fmt.Errorf("请输入有效域名或 IP")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("请输入有效域名")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", fmt.Errorf("请输入有效域名")
			}
		}
	}
	return prefix + host, nil
}
