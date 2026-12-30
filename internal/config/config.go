package config

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/pricing"
	"github.com/fishioon/aicat/internal/traffic"
	"go.yaml.in/yaml/v4"
	"golang.org/x/net/idna"
)

type MessageExecution struct {
	TriggerMaxAge string `yaml:"triggerMaxAge,omitempty"`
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
	PluginID       string `yaml:"plugin_id,omitempty" json:"plugin_id,omitempty"`
	ID             string `yaml:"channel_id" json:"channel_id"`
	AccountID      string `yaml:"account_id,omitempty" json:"account_id,omitempty"`
	Username       string `yaml:"username,omitempty" json:"username,omitempty"`
	AccountName    string `yaml:"account_name,omitempty" json:"account_name,omitempty"`
	OrganizationID string `yaml:"organization_id,omitempty" json:"organization_id,omitempty"`
	Endpoint       string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Name           string `yaml:"name,omitempty" json:"name,omitempty"`
}

func (c Channel) CursorSource() string {
	if c.PluginID != "" {
		return c.PluginID
	}
	return c.Endpoint
}

func (c Channel) ExtensionID() string {
	return "channel@" + c.ID + ":" + url.QueryEscape(c.AccountID)
}

func (c Channel) StateDir(home string) string {
	source := c.PluginID
	if source == "" {
		source = "http@" + c.ID
	}
	return filepath.Join(layout.Channels(home), source, fmt.Sprintf("%x", sha256.Sum256([]byte(c.AccountID))))
}

func (c Channel) CredentialPath(home string) string {
	return filepath.Join(layout.Credentials(home), "accounts", c.ID, fmt.Sprintf("%x.json", sha256.Sum256([]byte(c.AccountID))))
}

func ValidAccountID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n")
}

type Extension struct {
	ACPGateway        bool   `yaml:"acpGateway,omitempty"`
	ACPAlternateModel string `yaml:"acpAlternateModel,omitempty"`
	ACPRevision       string `yaml:"acpRevision,omitempty"`
	// AccountSession is a non-secret marker. Never resume a thread after a new login.
	AccountSession  string                   `yaml:"accountSession,omitempty"`
	DefaultModel    string                   `yaml:"defaultModel,omitempty"`
	TriggerDefaults map[string]RoomOverrides `yaml:"triggerDefaults,omitempty"`
	Channel         *Channel                 `yaml:"channel,omitempty"`
	Enabled         bool                     `yaml:"enabled"`
	Values          map[string]any           `yaml:",inline"`
}

const (
	NPMOfficial = "npm"
	NPMMirror   = "npmmirror"
)

func validateNPMRegistry(name string) error {
	if name != NPMOfficial && name != NPMMirror {
		return fmt.Errorf("npmRegistry must be npm or npmmirror")
	}
	return nil
}

type Provider struct {
	ID         string   `yaml:"id"`
	Name       string   `yaml:"name"`
	BaseURL    string   `yaml:"baseUrl"`
	Credential string   `yaml:"credential,omitempty"`
	Disabled   []string `yaml:"disabled,omitempty"`
}

type Config struct {
	Pricing          map[string]pricing.Policy `yaml:"pricing,omitempty"`
	Providers        []Provider                `yaml:"providers,omitempty"`
	NPMRegistry      string                    `yaml:"npmRegistry"`
	MessageExecution MessageExecution          `yaml:"messageExecution,omitempty"`
	Prompts          Prompts                   `yaml:"prompts,omitempty"`
	RoomDefaults     RoomDefaults              `yaml:"roomDefaults"`
	Schedules        map[string]Schedule       `yaml:"schedules,omitempty"`
	UI               Preferences               `yaml:"ui"`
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

func Load(home string) (Config, error) {
	var c Config
	c.NPMRegistry = NPMOfficial
	c.UI = Preferences{Language: "system", Theme: "system"}
	c.Extensions = map[string]Extension{"traffic": {Enabled: true}}
	c.RoomDefaults = defaultRoomDefaults()
	c.Gateway.Addr, c.Gateway.BufferedBodyLimit = "127.0.0.1:9981", 1<<20
	c.Traffic.MaxRecords, c.Traffic.MaxBodyBytes, c.Traffic.MaxTotalBodyBytes = 2000, 256<<10, 64<<20
	if err := os.MkdirAll(home, 0700); err != nil {
		return c, err
	}
	path := layout.Config(home)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if data, err = yaml.Dump(c); err == nil {
			err = os.WriteFile(path, data, 0600)
		}
	} else if err == nil {
		err = yaml.Load(data, &c)
	}
	if err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	if migrated, err := migrateChannelKeys(home, c.Extensions); err != nil {
		return c, err
	} else if migrated {
		return Load(home)
	}
	if files := c.Gateway.Public; files != nil && files.BaseURL != "" {
		u, err := url.Parse(files.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || strings.ContainsAny(files.BaseURL, "?#") {
			return c, fmt.Errorf("gateway.public.baseUrl must be an HTTP(S) URL without credentials, query or fragment")
		}
		files.BaseURL = strings.TrimRight(u.String(), "/") + "/"
	}
	if _, ok := c.Extensions["traffic"]; !ok {
		if c.Extensions == nil {
			c.Extensions = map[string]Extension{}
		}
		c.Extensions["traffic"] = Extension{Enabled: true}
	}
	for _, err := range []error{validateNPMRegistry(c.NPMRegistry), c.UI.Validate(), c.RoomDefaults.Validate(), c.Prompts.Validate(), c.validateMessageAgents(), c.validateChannels()} {
		if err != nil {
			return c, err
		}
	}
	for id, policy := range c.Pricing {
		if id == "" || !(policy.Rate >= 0 && policy.Rate <= pricing.PriceMost) {
			return c, fmt.Errorf("invalid pricing rate for %q", id)
		}
	}
	if _, err := c.TriggerMaxAge(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Config) validateMessageAgents() error {
	for id, e := range c.Extensions {
		if e.AccountSession != "" && !ValidChannelID(id) {
			return fmt.Errorf("无效的账号插件标识 %q", id)
		}
	}
	// Package-backed defaults may be temporarily unavailable after uninstall.
	if id := c.RoomDefaults.Agent; id != "" && !ValidChannelID(id) {
		return fmt.Errorf("无效的消息 Agent 标识 %q", id)
	}
	return nil
}

func ValidChannelID(id string) bool {
	return id != "" && len(id) <= 128 && id != "." && id != ".." && strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789._-") == ""
}

func (c Channel) Valid() bool {
	managed := ValidChannelID(c.PluginID) && c.Endpoint == ""
	http := c.PluginID == "" && c.Endpoint != ""
	return (managed || http) && ValidChannelID(c.ID) && ValidAccountID(c.AccountID)
}

func (c Config) validateChannels() error {
	for key, ext := range c.Extensions {
		if ch := ext.Channel; ch != nil && (!ch.Valid() || key != ch.ExtensionID()) {
			return fmt.Errorf("无效渠道账号配置 %s", key)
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
