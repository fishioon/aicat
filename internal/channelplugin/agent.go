package channelplugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

const AgentFormat = "agent"
const CodexPackage = "@openai/codex"

type AgentManifest struct {
	Protocol string   `json:"protocol"`
	Bin      string   `json:"bin"`
	Args     []string `json:"args,omitempty"`
	RoomArgs []string `json:"roomArgs,omitempty"`
}

func (d Descriptor) officialCodex() bool {
	return d.ID == config.DefaultMessageAgent && d.Format == AgentFormat && d.Package == CodexPackage && d.Source == ""
}

// The official CLI publishes a standard npm bin without AICat metadata.
func inspectAgent(dir string, d Descriptor) (pluginFiles, error) {
	pkg, err := readPackage(dir)
	if err != nil {
		return pluginFiles{}, err
	}
	if pkg.Name != d.Package || !validVersion(pkg.Version) || (d.Version != "" && d.Version != pkg.Version) {
		return pluginFiles{}, errors.New("Agent 包名或版本与安装记录不一致")
	}
	a := &AgentManifest{Protocol: "app-server", Bin: "codex"}
	if !d.officialCodex() {
		if d.ID == config.DefaultMessageAgent || pkg.Aicat == nil || pkg.Aicat.API != 1 || pkg.Aicat.ID != d.ID || pkg.Aicat.ChannelID != "" || pkg.Aicat.Agent == nil || pkg.Aicat.Agent.Protocol != "acp" {
			return pluginFiles{}, errors.New("Agent 扩展须声明 API 1 和 ACP 协议")
		}
		a = pkg.Aicat.Agent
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
func verifyCodex(ctx context.Context, stage string, files pluginFiles) error {
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, BunPath(rt), "--no-install", "--no-env-file", files.entry, "--version")
	cmd.Dir = stage
	cmd.Env = RuntimeEnv(rt, stage, os.TempDir())
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || strings.TrimSpace(string(out)) != "codex-cli "+files.version {
		return errors.New("Codex 版本校验失败，请检查当前平台的安装包")
	}
	return nil
}
