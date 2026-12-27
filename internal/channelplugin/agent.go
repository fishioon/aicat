package channelplugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent/manifest"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

const AgentFormat = "agent"

type AgentManifest struct {
	ModelAPI string   `json:"modelApi"`
	Protocol string   `json:"protocol"`
	Bin      string   `json:"bin"`
	Args     []string `json:"args,omitempty"`
	RoomArgs []string `json:"roomArgs,omitempty"`
}

func (d Descriptor) nativeAgent() (manifest.Package, bool) {
	spec, ok := agentcatalog.Lookup(d.ID)
	return spec, ok && d.Format == AgentFormat && d.Package == spec.NPM && d.Source == ""
}

func inspectAgent(stage, dir string, d Descriptor) (pluginFiles, error) {
	pkg, err := readPackage(dir)
	if err != nil {
		return pluginFiles{}, err
	}
	if pkg.Name != d.Package || !validVersion(pkg.Version) || (d.Version != "" && d.Version != pkg.Version) {
		return pluginFiles{}, errors.New("Agent 包名或版本与安装记录不一致")
	}
	var a *AgentManifest
	if spec, ok := d.nativeAgent(); ok {
		a = &AgentManifest{Protocol: spec.Protocol, Bin: spec.Bin, ModelAPI: spec.ModelAPI}
		if spec.PlatformBinary {
			// Select the official platform dependency without running npm postinstall.
			osName, arch := runtime.GOOS, runtime.GOARCH
			file := spec.Bin
			if osName == "windows" {
				osName = "win32"
				file += ".exe"
			}
			if arch == "amd64" {
				arch = "x64"
			}
			name := spec.NPM + "-" + osName + "-" + arch
			base, err := packageDirectory(stage, name)
			if err != nil {
				return pluginFiles{}, errors.New("缺少当前平台的 Agent 安装包")
			}
			dep, err := readPackage(base)
			if err != nil || dep.Name != name || dep.Version != pkg.Version {
				return pluginFiles{}, errors.New("Agent 平台包版本不一致")
			}
			entry, err := safeEntry(base, file)
			return pluginFiles{entry: entry, version: pkg.Version, agent: a}, err
		}
	} else {
		if _, reserved := agentcatalog.Lookup(d.ID); reserved || pkg.Aicat == nil || pkg.Aicat.API != 1 || pkg.Aicat.ID != d.ID || pkg.Aicat.ChannelID != "" || pkg.Aicat.Agent == nil || pkg.Aicat.Agent.Protocol != "acp" {
			return pluginFiles{}, errors.New("Agent 扩展须声明 API 1 和 ACP 协议")
		}
		a = pkg.Aicat.Agent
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
	if a.Bin == "" || bins[a.Bin] == "" {
		return pluginFiles{}, errors.New("找不到 Agent 的 npm bin 入口")
	}
	path, err := safeEntry(dir, bins[a.Bin])
	if err != nil {
		return pluginFiles{}, err
	}
	return pluginFiles{entry: path, version: pkg.Version, agent: a}, nil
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
func verifyAgentVersion(ctx context.Context, stage string, files pluginFiles, spec manifest.Package) error {
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, BunPath(rt), "--no-install", "--no-env-file", files.entry, "--version")
	if spec.PlatformBinary || spec.ReleaseManifest != "" {
		cmd = exec.CommandContext(ctx, files.entry, "--version")
	}
	cmd.Dir = stage
	cmd.Env = RuntimeEnv(rt, stage, os.TempDir())
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	version := strings.TrimSpace(string(out))
	version = strings.TrimSuffix(version, spec.VersionSuffix)
	if err != nil || version != spec.VersionPrefix+files.version {
		return errors.New("Agent 版本校验失败，请检查当前平台的安装包")
	}
	return nil
}
