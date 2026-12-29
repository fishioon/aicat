package channelplugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent/manifest"
	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

const AgentFormat = "agent"

type AgentManifest struct {
	NativeAuth bool     `json:"nativeAuth,omitempty"`
	ModelAPI   string   `json:"modelApi"`
	Protocol   string   `json:"protocol"`
	Bin        string   `json:"bin"`
	Args       []string `json:"args,omitempty"`
	RoomArgs   []string `json:"roomArgs,omitempty"`
}

func (d Descriptor) nativeAgent() (manifest.Package, bool) {
	spec, ok := agentcatalog.Lookup(d.ID)
	return spec, ok && d.Format == AgentFormat && d.Package == spec.NPM && d.Source == ""
}

func checkAgentMetadata(dir string, m *Manifest) error {
	if len(m.Name) > 128 || strings.TrimSpace(m.Name) != m.Name || len(m.Summaries) > 16 {
		return errors.New("Agent 名称或简介无效")
	}
	for lang, summary := range m.Summaries {
		if len(lang) > 32 || len(summary) > 1024 {
			return errors.New("Agent 多语言简介过长")
		}
	}
	if m.Icon != "" {
		file, err := safeEntry(dir, m.Icon)
		if err != nil {
			return err
		}
		mime := map[string]string{".png": "image/png", ".svg": "image/svg+xml", ".webp": "image/webp"}[strings.ToLower(filepath.Ext(file))]
		info, err := os.Stat(file)
		if err != nil || mime == "" || info.Size() == 0 || info.Size() > 128<<10 {
			return errors.New("Agent 图标须为 128 KiB 以内的 PNG、SVG 或 WebP")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		m.Icon = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	}
	return nil
}

func inspectAgent(dir string, d Descriptor) (pluginFiles, error) {
	pkg, err := readPackage(dir)
	if err != nil {
		return pluginFiles{}, err
	}
	if pkg.Name != d.Package || !validVersion(pkg.Version) || (d.Version != "" && d.Version != pkg.Version) {
		return pluginFiles{}, errors.New("Agent 包名或版本与安装记录不一致")
	}
	var a *AgentManifest
	var metadata Manifest
	if spec, ok := d.nativeAgent(); ok {
		a = &AgentManifest{Protocol: spec.Protocol, Bin: spec.Bin, ModelAPI: spec.ModelAPI}
	} else if d.ACP != nil {
		a = &AgentManifest{Protocol: "acp", Args: d.ACP.Args, Bin: filepath.Base(pkg.Name)}
	} else {
		if _, reserved := agentcatalog.Lookup(d.ID); reserved || pkg.Aicat == nil || pkg.Aicat.API != 1 || pkg.Aicat.ID != d.ID || pkg.Aicat.ChannelID != "" || pkg.Aicat.Agent == nil || pkg.Aicat.Agent.Protocol != "acp" {
			return pluginFiles{}, errors.New("Agent 扩展须声明 API 1 和 ACP 协议")
		}
		a = pkg.Aicat.Agent
		metadata = *pkg.Aicat
		if err := checkAgentMetadata(dir, &metadata); err != nil {
			return pluginFiles{}, err
		}
		if a.NativeAuth && a.ModelAPI != "" {
			return pluginFiles{}, errors.New("原生 ACP 登录不能同时指定网关 modelApi")
		}
		switch a.ModelAPI {
		case "", "responses", "chat", "anthropic":
		default:
			return pluginFiles{}, errors.New("Agent 扩展声明了不支持的 modelApi")
		}
		if len(a.Args)+len(a.RoomArgs) > 64 {
			return pluginFiles{}, errors.New("Agent 启动参数过多")
		}
		for _, arg := range slices.Concat(a.Args, a.RoomArgs) {
			if strings.ContainsRune(arg, 0) {
				return pluginFiles{}, errors.New("Agent 启动参数无效")
			}
		}
	}
	var bins map[string]string
	if json.Unmarshal(pkg.Bin, &bins) != nil {
		var entry string
		if json.Unmarshal(pkg.Bin, &entry) == nil {
			bins = map[string]string{filepath.Base(pkg.Name): entry}
		}
	}
	if d.ACP != nil && bins[a.Bin] == "" {
		// npx also accepts a single command or aliases of the same entry.
		var target string
		for bin, path := range bins {
			if target != "" && path != target {
				return pluginFiles{}, errors.New("npm 包有多个入口，无法确定 ACP 命令")
			}
			a.Bin, target = bin, path
		}
	}
	if a.Bin == "" || bins[a.Bin] == "" {
		return pluginFiles{}, errors.New("找不到 Agent 的 npm bin 入口")
	}
	path, err := safeEntry(dir, bins[a.Bin])
	if err != nil {
		return pluginFiles{}, err
	}
	return pluginFiles{entry: path, version: pkg.Version, agent: a, manifest: metadata}, nil
}

// External packages can opt into the same isolated profile and login as
// Registry agents. Keep their install source and update path unchanged.
func (files pluginFiles) runtimeACP(d Descriptor) *ACPLaunch {
	if files.agent != nil && files.agent.NativeAuth {
		return &ACPLaunch{NativeOnly: true}
	}
	return d.ACP
}

func (s *Store) ResolveAgent(id string) (Resolved, error) {
	res, err := s.Resolve(id)
	if err != nil || res.Agent == nil {
		return Resolved{}, errors.New("Agent 扩展不可用，请检查安装")
	}
	return res, nil
}

// Verify the platform-specific optional dependency before switching versions.
// Never execute a third-party Agent during installation.
func verifyAgentVersion(ctx context.Context, stage string, files pluginFiles, spec manifest.Package, network []string) error {
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, BunPath(rt), "--no-install", "--no-env-file", files.entry, "--version")
	cmd.Dir = stage
	cmd.Env = versionEnvironment(RuntimeEnv(rt, stage, os.TempDir()), network)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	version := strings.TrimSpace(string(out))
	if err != nil || version != spec.VersionPrefix+files.version {
		return errors.New("Agent 版本校验失败，请检查当前平台的安装包")
	}
	return nil
}

func versionEnvironment(env, network []string) []string {
	return transport.ProtectProxyCredentials(AgentEnvironment(env, network))
}
