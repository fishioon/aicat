package config

import (
	"fmt"
	"github.com/fishioon/aicat/internal/traffic"
	"gopkg.in/yaml.v3"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	MessageExecution struct {
		CodexBinary   string `yaml:"codexBinary,omitempty"`
		TriggerMaxAge string `yaml:"triggerMaxAge,omitempty"`
	} `yaml:"messageExecution,omitempty"`
	RoomDefaults RoomDefaults        `yaml:"roomDefaults"`
	Schedules    map[string]Schedule `yaml:"schedules,omitempty"`
	UI           Preferences         `yaml:"ui"`
	Navigation   struct {
		Pinned []string `yaml:"pinned"`
	} `yaml:"navigation"`
	SystemProxy struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"systemProxy"`
	// Extensions holds each extension's section by its ID: its switch now,
	// its own settings later.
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
	Directory    string `yaml:"directory"`
	BaseURL      string `yaml:"baseURL,omitempty"`
	LoopbackPort uint16 `yaml:"loopbackPort,omitempty"`
}

// Extension is an extension's section in aicat.yaml.
type Extension struct {
	// Enabled is off by default except for the traffic extension.
	Enabled bool           `yaml:"enabled"`
	Values  map[string]any `yaml:",inline"`
}

// ExtensionEnabled reports whether the extension of this ID is turned on.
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
	// Do not silently ignore configured script rules after removing their executor.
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
	if files := c.Gateway.PublicFiles; files != nil && files.BaseURL != "" {
		u, err := url.Parse(files.BaseURL)
		if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("gateway.publicFiles.baseURL 需要公开 HTTPS 目录 URL 或本机 HTTP 目录 URL")
		}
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
	return c, nil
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
	if host, _, err := net.SplitHostPort(authority); err == nil {
		authority = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(authority)), ".")
}
