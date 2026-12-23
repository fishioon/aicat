package config

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/traffic"
	"golang.org/x/net/idna"
	"gopkg.in/yaml.v3"
)

const DefaultMessageAgent = "codex"

var validAgentName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

type ACPCommand struct {
	Command  string   `yaml:"command"`
	Args     []string `yaml:"args,omitempty"`
	RoomArgs []string `yaml:"roomArgs,omitempty"`
}

type MessageAgent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type MessageExecution struct {
	CodexMirror   bool                  `yaml:"codexMirror,omitempty"`
	ACPAgents     map[string]ACPCommand `yaml:"acpAgents,omitempty"`
	CodexBinary   string                `yaml:"codexBinary,omitempty"`
	TriggerMaxAge string                `yaml:"triggerMaxAge,omitempty"`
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

type PublicContent struct {
	Directory string `yaml:"directory"`
	BaseURL   string `yaml:"baseUrl,omitempty"`
}

type Channel struct {
	ID       string `yaml:"channel_id" json:"channel_id"`
	Username string `yaml:"username" json:"username"`
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Name     string `yaml:"name,omitempty" json:"name,omitempty"`
}

// The extensions map and desktop RPC use string IDs. A channel ID cannot contain ':'.
func (c Channel) ExtensionID() string { return c.ID + ":" + c.Username }

func (c Channel) UsernameKey() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(c.Username))) }

func (c Channel) StateDir(home string) string {
	return filepath.Join(home, "state", "channels", c.ID, c.UsernameKey())
}
func (c Channel) CredentialPath(home string) string {
	return filepath.Join(home, "credentials", "channels", c.ID, c.UsernameKey()+".json")
}

func ValidUsername(u string) bool {
	return u != "" && len(u) <= 256 && strings.TrimSpace(u) == u && !strings.ContainsAny(u, "\x00\r\n")
}

type Extension struct {
	Channel *Channel       `yaml:"channel,omitempty"`
	Enabled bool           `yaml:"enabled"`
	Values  map[string]any `yaml:",inline"`
}

type Config struct {
	ExtraPaths       []string            `yaml:"extraPaths,omitempty"`
	MessageExecution MessageExecution    `yaml:"messageExecution,omitempty"`
	Prompts          Prompts             `yaml:"prompts,omitempty"`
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
		Addr              string         `yaml:"addr"`
		InterceptHosts    []string       `yaml:"interceptHosts"`
		BufferedBodyLimit int64          `yaml:"bufferedBodyLimit"`
		Public            *PublicContent `yaml:"public,omitempty"`
	} `yaml:"gateway"`
	Traffic struct {
		Recording         bool     `yaml:"recording"`
		PinnedDomains     []string `yaml:"pinnedDomains,omitempty"`
		MaxRecords        int      `yaml:"maxRecords"`
		MaxBodyBytes      int64    `yaml:"maxBodyBytes"`
		MaxTotalBodyBytes int64    `yaml:"maxTotalBodyBytes"`
	} `yaml:"traffic"`
}

var defaultExtraPaths = sync.OnceValue(func() []string {
	var dirs []string
	if runtime.GOOS == "windows" {
		dirs = []string{filepath.Join(os.Getenv("APPDATA"), "npm")}
	} else {
		home, _ := os.UserHomeDir()
		brew := "/home/linuxbrew/.linuxbrew/bin"
		if runtime.GOOS == "darwin" {
			brew = "/opt/homebrew/bin"
		}
		dirs = []string{brew, "/usr/local/bin", filepath.Join(home, ".local", "bin")}
	}
	return slices.DeleteFunc(dirs, func(dir string) bool {
		info, err := os.Stat(dir)
		return !filepath.IsAbs(dir) || err != nil || !info.IsDir()
	})
})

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
	if err := normalizeChannelExtensions(c.Extensions); err != nil {
		return c, err
	}
	if files := c.Gateway.Public; files != nil && files.BaseURL != "" {
		u, err := url.Parse(files.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || strings.ContainsAny(files.BaseURL, "?#") {
			return c, fmt.Errorf("gateway.public.baseUrl must be an HTTP(S) URL without credentials, query or fragment")
		}
		files.BaseURL = strings.TrimRight(u.String(), "/") + "/"
	}
	if len(c.ExtraPaths) == 0 {
		c.ExtraPaths = slices.Clone(defaultExtraPaths())
	}
	if _, ok := c.Extensions["traffic"]; !ok {
		if c.Extensions == nil {
			c.Extensions = map[string]Extension{}
		}
		c.Extensions["traffic"] = Extension{Enabled: true}
	}
	for _, err := range []error{c.UI.Validate(), c.RoomDefaults.Validate(), c.Prompts.Validate(), c.validateMessageAgents(), c.validateChannels()} {
		if err != nil {
			return c, err
		}
	}
	if _, err := c.TriggerMaxAge(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Config) validateMessageAgents() error {
	for id, cmd := range c.MessageExecution.ACPAgents {
		if !validAgentName.MatchString(id) || id == DefaultMessageAgent || strings.TrimSpace(cmd.Command) == "" || strings.ContainsRune(cmd.Command, 0) {
			return fmt.Errorf("messageExecution.acpAgents.%s 配置无效", id)
		}
	}
	if id := c.RoomDefaults.Settings().Agent; id != DefaultMessageAgent {
		_, err := c.MessageExecution.ACPCommand(id)
		return err
	}
	return nil
}

func ValidChannelID(id string) bool {
	return id != "" && len(id) <= 128 && id != "." && id != ".." && strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789._-") == ""
}

func legacyExtension(key string, ch Channel) bool {
	return key == fmt.Sprintf("ch-%x", sha256.Sum256([]byte(ch.ID+"\x00"+ch.Username)))
}

func normalizeChannelExtensions(exts map[string]Extension) error {
	for key, ext := range exts {
		if ch := ext.Channel; ch != nil && legacyExtension(key, *ch) {
			if _, exists := exts[ch.ExtensionID()]; exists {
				return fmt.Errorf("渠道账号配置重复 %s", ch.ID)
			}
			delete(exts, key)
			exts[ch.ExtensionID()] = ext
		}
	}
	return nil
}

func (c Config) validateChannels() error {
	for key, ext := range c.Extensions {
		if ch := ext.Channel; ch != nil && (!ValidChannelID(ch.ID) || !ValidUsername(ch.Username) || key != ch.ExtensionID()) {
			return fmt.Errorf("无效渠道账号配置 %s", key)
		}
	}
	return nil
}

func (c MessageExecution) Agents() []MessageAgent {
	result := []MessageAgent{{DefaultMessageAgent, "Codex"}}
	for _, id := range slices.Sorted(maps.Keys(c.ACPAgents)) {
		result = append(result, MessageAgent{id, id})
	}
	return result
}

func (c MessageExecution) ACPCommand(id string) (ACPCommand, error) {
	if cmd, ok := c.ACPAgents[id]; ok {
		return cmd, nil
	}
	return ACPCommand{}, fmt.Errorf("未知消息 Agent %q", id)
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
