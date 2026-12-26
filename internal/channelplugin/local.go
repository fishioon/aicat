package channelplugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/fishioon/aicat/internal/agent/manifest"
	"github.com/fishioon/aicat/internal/fileio"
)

// Only built-in descriptors can bind an executable outside the package.
// Pin the resolved path so later PATH changes cannot redirect a Room.
func localPath(spec manifest.Package, pin string) (string, error) {
	for _, candidate := range spec.LocalPaths {
		bin, err := exec.LookPath(candidate)
		if err != nil || !filepath.IsAbs(bin) {
			continue
		}
		path, err := filepath.EvalSymlinks(bin)
		if err == nil && (pin == "" || pin == localPin(path)) {
			return path, nil
		}
	}
	return "", fmt.Errorf("未找到 %s，请安装 %s 后重新接入", spec.Bin, spec.Name)
}
func localPin(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(path))) }

func resolveLocal(spec manifest.Package, i Installation) (pluginFiles, error) {
	if i.LockSHA256 == "" {
		return pluginFiles{}, fmt.Errorf("请重新接入 %s", spec.Name)
	}
	path, err := localPath(spec, i.LockSHA256)
	if err != nil {
		return pluginFiles{}, err
	}
	return pluginFiles{entry: path, version: i.Version, agent: &AgentManifest{Bin: spec.Bin, Protocol: spec.Protocol, ModelAPI: spec.ModelAPI}}, nil
}

var cliVersion = regexp.MustCompile(`\b[0-9]+\.[0-9]+\.[0-9]+\b`)

func (s *Store) bindLocal(ctx context.Context, spec manifest.Package, old *Installation) error {
	if err := s.stage(ctx, spec.ID, "verifying"); err != nil {
		return err
	}
	path, err := localPath(spec, "")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "aicat-cli-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir = tmp
	cmd.Env = RuntimeEnv(os.Getenv("PATH"), tmp, tmp)
	out, err := cmd.Output()
	v := cliVersion.FindString(string(out))
	if err != nil || v == "" {
		return fmt.Errorf("无法启动 %s，请检查 %s --version", spec.Name, spec.Bin)
	}
	if old != nil && old.Version == v && old.LockSHA256 == localPin(path) {
		return errUnchanged
	}
	if err = s.stage(ctx, spec.ID, "activating"); err != nil {
		return err
	}
	if err = os.MkdirAll(s.root(spec.ID), 0700); err != nil {
		return err
	}
	raw, _ := json.Marshal(Installation{Package: spec.NPM, Version: v, InstalledAt: time.Now().UTC().Format(time.RFC3339Nano), LockSHA256: localPin(path)})
	return fileio.ReplaceSynced(filepath.Join(s.root(spec.ID), "current.json"), raw)
}
