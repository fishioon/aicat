package channelplugin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/config"
	"golang.org/x/mod/semver"
)

const acpIndex = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"
const acpPrefix = "acp:"

// Persist the verified launch settings alongside the installed version. Starting
// an installed Agent never fetches the index or silently changes the command.
type ACPLaunch struct {
	NativeOnly bool              `json:"-"` // Installed npm wrapper using the CLI's ACP account, not a Registry source.
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Gateway    bool              `json:"gateway,omitempty"`
}

type ACPEntry struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Repository  string            `json:"repository,omitempty"`
	Website     string            `json:"website,omitempty"`
	Version     string            `json:"version"`
	Package     string            `json:"package"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env,omitempty"`
}

// Display labels only. Keep Registry IDs, package names and launch settings intact.
var acpDisplayNames = map[string]string{
	"@agentclientprotocol/claude-agent-acp": "Claude",
	"@tencent-ai/codebuddy-code":            "CodeBuddy",
}

var acpPackage = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

// Only accept the registry's update switches, never credentials, PATH, HOME
// or variables that can change how the runtime loads code.
var updateSwitch = regexp.MustCompile(`^[A-Z][A-Z0-9_]*_(DISABLE_AUTO_UPDATE|AUTO_UPDATE_ENABLED)$`)

func validLaunch(a *ACPLaunch) bool {
	if len(a.Args) > 64 || len(a.Env) > 16 {
		return false
	}
	for _, arg := range a.Args {
		if len(arg) > 4096 || strings.ContainsAny(arg, "\x00\r\n") {
			return false
		}
	}
	for k, v := range a.Env {
		if !updateSwitch.MatchString(k) || !slices.Contains([]string{"true", "false", "0", "1"}, v) {
			return false
		}
	}
	return true
}

func parseACPIndex(data []byte) ([]ACPEntry, error) {
	var index struct {
		Version string
		Agents  []json.RawMessage
	}
	type agent struct {
		ID, Name, Description, Version string
		Repository, Website            string
		Distribution                   struct {
			NPX *struct {
				Package string
				Args    []string
				Env     map[string]string
			}
		}
	}
	if json.Unmarshal(data, &index) != nil || semver.Major("v"+index.Version) != "v1" {
		return nil, errors.New("ACP Registry 格式或版本无效")
	}
	entries := []ACPEntry{}
	seen := map[string]bool{}
	for _, raw := range index.Agents {
		var a agent
		if json.Unmarshal(raw, &a) != nil {
			continue
		}
		n := a.Distribution.NPX
		if n == nil || !config.ValidChannelID(a.ID) || len(a.ID) > 124 || strings.TrimSpace(a.Name) == "" || len(a.Name) > 128 || len(a.Description) > 4096 {
			continue
		}
		pkg := strings.TrimSuffix(n.Package, "@"+a.Version)
		if !validVersion(a.Version) || semver.Prerelease("v"+a.Version) != "" || !semver.IsValid("v"+a.Version) {
			continue
		}
		if !validPackage(pkg) || !acpPackage.MatchString(pkg) || !validLaunch(&ACPLaunch{Args: n.Args, Env: n.Env}) {
			continue
		}
		if seen[a.ID] {
			return nil, errors.New("ACP Registry 标识重复")
		}
		seen[a.ID] = true
		entries = append(entries, ACPEntry{
			ID: a.ID, Name: cmp.Or(acpDisplayNames[pkg], a.Name), Description: a.Description,
			Repository: a.Repository, Website: a.Website,
			Version: a.Version, Package: pkg, Args: n.Args, Env: n.Env,
		})
	}
	if len(entries) == 0 {
		return nil, errors.New("ACP Registry 没有可用的 npm 条目")
	}
	return entries, nil
}

func ACPRegistry(ctx context.Context) ([]ACPEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, acpRegistryURL(), nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法读取 ACP Registry: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("ACP Registry: HTTP %d", res.StatusCode)
	}
	const max = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil || len(raw) > max {
		return nil, errors.New("ACP Registry 下载失败或内容过大")
	}
	return parseACPIndex(raw)
}

func resolveACP(ctx context.Context, source, expected string, old *Descriptor) (Descriptor, error) {
	entries, err := ACPRegistry(ctx)
	if err != nil {
		return Descriptor{}, err
	}
	return matchACP(entries, source, expected, old)
}

func matchACP(entries []ACPEntry, source, expected string, old *Descriptor) (Descriptor, error) {
	for _, e := range entries {
		if source != acpPrefix+e.ID {
			continue
		}
		if expected != "" && expected != e.Package+"@"+e.Version {
			return Descriptor{}, errors.New("ACP Registry 条目已变化，请刷新后重试")
		}
		d := Descriptor{
			ID: "acp-" + e.ID, Source: source, Format: AgentFormat, Registry: registry(),
			Name: e.Name, Package: e.Package, Version: e.Version, Publisher: "ACP Registry", Summary: e.Description,
			ACP: &ACPLaunch{Args: e.Args, Env: e.Env},
		}
		if old != nil {
			if old.ACP == nil || old.ID != d.ID || old.Package != d.Package {
				return Descriptor{}, errors.New("ACP Registry 包身份已改变")
			}
			if semver.Compare("v"+d.Version, "v"+old.Version) < 0 {
				return Descriptor{}, errors.New("ACP Registry 版本低于已安装版本")
			}
			// Preserve the original profile directory for older gateway-first installs.
			d.ACP.Gateway = old.ACP.Gateway
			if old.Version == d.Version && slices.Equal(old.ACP.Args, e.Args) && maps.Equal(old.ACP.Env, e.Env) {
				return d, errUnchanged
			}
		}
		return d, validateDescriptor(d)
	}
	return Descriptor{}, errors.New("ACP Registry 中没有该 npm Agent")
}

// A user explicitly requested installation and detection. Run only initialize,
// with a throwaway profile, no Room, no account and no model endpoint.
func probeACP(ctx context.Context, files pluginFiles, d Descriptor, network []string) error {
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "aicat-acp-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, BunPath(rt), append([]string{"--no-install", "--no-env-file", files.entry}, files.agent.Args...)...)
	cmd.Dir = dir
	cmd.Env = append(d.ACP.Environment(rt, dir, dir), network...)
	c, err := transport.Start(cmd, "2.0")
	if err != nil {
		return err
	}
	defer c.Stop()
	_, err = c.InitializeACP(ctx, true)
	if err != nil {
		return fmt.Errorf("ACP 检测失败: %w", err)
	}
	return nil
}

// Older installations selected a source at installation. A saved preference
// takes precedence and survives package upgrades.
func (a *ACPLaunch) ModelAPI(s config.Extension, fallback string) string {
	if a == nil || a.NativeOnly || s.ACPGateway == nil {
		return fallback
	}
	if *s.ACPGateway {
		return "chat"
	}
	return ""
}

// Keep the original profile for the original source. Gateway credentials and
// native subscriptions must not compete for the same configuration.
func (a *ACPLaunch) Home(home, id, api string) string {
	if a != nil && a.Gateway != (api != "") {
		return filepath.Join(home, "agent-sessions-alt", id)
	}
	return AgentHome(home, id)
}
func AgentHome(home, id string) string { return filepath.Join(home, "agent-sessions", id) }

func (a *ACPLaunch) Environment(rt, home, tmp string) []string {
	env := RuntimeEnv(rt, home, tmp)
	for k, v := range a.Env {
		env = append(env, k+"="+v)
	}
	return env
}
