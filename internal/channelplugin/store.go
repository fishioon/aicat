package channelplugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
)

type Descriptor struct {
	Source    string `json:"source,omitempty"`
	Reference string `json:"reference,omitempty"`
	Format    string `json:"format,omitempty"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Package   string `json:"package"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	Registry  string `json:"registry"`
}

var Catalog = []Descriptor{
	{ID: "wecom", Name: "企业微信 BOT", Summary: "官方 OpenClaw 企业微信长连接机器人插件", Package: "@wecom/wecom-openclaw-plugin", Version: catalogVersion("2026.10.30"), Publisher: "WecomTeam", Registry: registry()},
	{ID: "wecom-local", Name: "企业微信客户端", Summary: "读取客户端会话消息到 Room，经授权可通过客户端发送文本", Format: "aicat", Package: "@aicat/wecom-local", Version: "0.1.11", Publisher: "aicat", Registry: registry()},
	{ID: "wechat-linux", Name: "Linux 微信", Summary: "经 Webox 读取备注以 webox. 开头的微信会话到 Room，经授权回复文本", Format: "aicat", Package: "@aicat/wechat-linux", Version: "0.1.3", Publisher: "aicat", Registry: registry()},
}

type Installation struct {
	Directory    string `json:"directory,omitempty"`
	SourceSHA256 string `json:"sourceSHA256,omitempty"`
	Revision     string `json:"revision,omitempty"`
	Package      string `json:"package"`
	Version      string `json:"version"`
	InstalledAt  string `json:"installedAt"`
	LockSHA256   string `json:"lockSHA256"`
}

type Store struct {
	home       string
	mu         sync.Mutex
	operations operationState
	statusMu   sync.Mutex
	statuses   map[string]Status
	checkedAt  time.Time
}

func New(home string) *Store { return &Store{home: home} }

func RuntimeDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "MacOS" {
		return filepath.Join(filepath.Dir(dir), "Resources", "channel-host"), nil
	}
	return filepath.Join(dir, "channel-host"), nil
}

func (s *Store) root(id string) string {
	return filepath.Join(s.home, "extensions", id)
}

func (s *Store) current(d Descriptor) (Installation, error) {
	var installed Installation
	raw, err := os.ReadFile(filepath.Join(s.root(d.ID), "current.json"))
	if err != nil {
		return installed, errors.New("请先安装渠道插件")
	}
	if err = json.Unmarshal(raw, &installed); err != nil || installed.Package != d.Package || !validVersion(installed.Version) || (installed.Directory != "" && (!strings.HasPrefix(installed.Directory, installed.Version+"-") || len(installed.Directory) > 200 || strings.Trim(installed.Directory, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.+_-") != "")) {
		return Installation{}, errors.New("渠道安装记录无效，请重新安装")
	}
	return installed, nil
}

var fixedVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

func validVersion(version string) bool {
	return len(version) <= 128 && fixedVersion.MatchString(version)
}

func installationDirectory(installed Installation) string {
	if installed.Directory != "" {
		return installed.Directory
	}
	return installed.Version
}

// Status describes one package for a desktop refresh. Operations recheck files before use.
type Status struct {
	Descriptor
	InstalledVersion   string
	Present, Installed bool
	Manifest           Manifest
}

// Statuses is a read-only display snapshot. Opening or changing a package
// always verifies the files afresh, independently of this snapshot.
func (s *Store) Statuses() map[string]Status {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.statuses != nil && time.Since(s.checkedAt) < 10*time.Second {
		return s.statuses
	}
	all, err := s.Descriptors()
	if err != nil {
		return nil
	}
	out := make(map[string]Status, len(all))
	for _, d := range all {
		_, err := os.Stat(s.root(d.ID))
		status := Status{Descriptor: d, Present: err == nil}
		if current, err := s.current(d); err == nil {
			status.InstalledVersion = current.Version
			files, err := s.verifyFiles(d, current)
			if err == nil && files.checkRuntime(d.Format) == nil {
				status.Installed = true
				status.Manifest = files.manifest
			}
		}
		out[d.ID] = status
	}
	s.statuses, s.checkedAt = out, time.Now()
	return out
}

func (s *Store) invalidateStatuses() {
	s.statusMu.Lock()
	s.statuses = nil
	s.statusMu.Unlock()
}

type pluginFiles struct {
	dir, version, entry string
	manifest            Manifest
}

func (s *Store) verified(d Descriptor) (pluginFiles, error) {
	installed, err := s.current(d)
	if err != nil {
		return pluginFiles{}, err
	}
	return s.verifyFiles(d, installed)
}

func (s *Store) verifyFiles(d Descriptor, installed Installation) (pluginFiles, error) {
	dir := filepath.Join(s.root(d.ID), installationDirectory(installed))
	var stamp Installation
	raw, err := os.ReadFile(filepath.Join(dir, "installation.json"))
	if err != nil || json.Unmarshal(raw, &stamp) != nil || stamp != installed {
		return pluginFiles{}, errors.New("渠道插件安装记录不一致，请重新安装")
	}
	lock, err := os.ReadFile(filepath.Join(dir, "bun.lock"))
	if err != nil {
		return pluginFiles{}, errors.New("渠道插件依赖锁缺失，请重新安装")
	}
	sum := sha256.Sum256(lock)
	if installed.LockSHA256 != hex.EncodeToString(sum[:]) {
		return pluginFiles{}, errors.New("渠道插件依赖锁已变更，请重新安装")
	}
	d.Version = installed.Version
	return inspect(dir, d)
}

// Resolved is a verified entry and its native capabilities for one open attempt.
type Resolved struct {
	Version  string
	Entry    string
	Manifest *Manifest
}

func (s *Store) Resolve(id string) (Resolved, error) {
	d, ok := s.Descriptor(id)
	if !ok {
		return Resolved{}, errors.New("未知渠道插件")
	}
	files, err := s.verified(d)
	if err != nil {
		return Resolved{}, err
	}
	if err := files.checkRuntime(d.Format); err != nil {
		return Resolved{}, err
	}
	result := Resolved{Entry: files.entry, Version: files.version}
	if d.Format == "aicat" {
		result.Manifest = &files.manifest
	}
	return result, nil
}

func (files pluginFiles) checkRuntime(format string) error {
	if format == "aicat" {
		return nil
	}
	runtime, err := RuntimeDir()
	if err != nil {
		return err
	}
	if !runtimeBound(files.dir, runtime) {
		return errors.New("渠道兼容层需要更新，请重新安装")
	}
	return nil
}

func (s *Store) RefreshRuntime(id string) error {
	d, ok := s.Descriptor(id)
	if !ok || d.Format == "aicat" {
		return nil
	}
	files, err := s.verified(d)
	if err != nil {
		return nil
	}
	runtime, err := RuntimeDir()
	if err != nil {
		return err
	}
	return bindRuntime(files.dir, runtime)
}

func runtimeBound(dir, directory string) bool {
	target := filepath.Join(directory, "shim")
	if runtime.GOOS == "windows" {
		for _, name := range []string{"package.json", "sdk.mjs", "text.mjs"} {
			want, err := os.ReadFile(filepath.Join(target, name))
			if err != nil {
				return false
			}
			got, err := os.ReadFile(filepath.Join(dir, "node_modules", "openclaw", name))
			if err != nil || !bytes.Equal(got, want) {
				return false
			}
		}
		return true
	}
	link, err := os.Readlink(filepath.Join(dir, "node_modules", "openclaw"))
	if err != nil || link != target {
		return false
	}
	_, err = os.Stat(filepath.Join(target, "sdk.mjs"))
	return err == nil
}

func bindRuntime(dir, directory string) error {
	if runtimeBound(dir, directory) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(directory, "shim", "package.json")); err != nil {
		return err
	}
	modules := filepath.Join(dir, "node_modules")
	link := filepath.Join(modules, ".openclaw-next")
	_ = os.RemoveAll(link)
	var err error
	if runtime.GOOS == "windows" {
		err = os.CopyFS(link, os.DirFS(filepath.Join(directory, "shim")))
	} else {
		err = os.Symlink(filepath.Join(directory, "shim"), link)
	}
	if err != nil {
		return err
	}
	defer os.RemoveAll(link)
	return replacePath(filepath.Join(modules, "openclaw"), link)
}

func replacePath(target, next string) error {
	parent := filepath.Dir(target)
	backup := ""
	if _, err := os.Lstat(target); err == nil {
		backup, err = os.MkdirTemp(parent, ".replaced-")
		if err != nil {
			return err
		}
		if err = os.Remove(backup); err != nil {
			return err
		}
		if err = os.Rename(target, backup); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(next, target); err != nil {
		if backup != "" {
			return errors.Join(err, os.Rename(backup, target))
		}
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return fileio.SyncDir(parent)
}

func inspect(dir string, d Descriptor) (pluginFiles, error) {
	packageDir := filepath.Join(dir, "node_modules", filepath.FromSlash(d.Package))
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return pluginFiles{}, err
	}
	resolvedPackage, err := filepath.EvalSymlinks(packageDir)
	if err != nil {
		return pluginFiles{}, err
	}
	if !withinDir(root, resolvedPackage) {
		return pluginFiles{}, errors.New("渠道包目录越界")
	}
	files := pluginFiles{dir: dir, version: d.Version}
	if d.Format == "aicat" {
		files.manifest, files.entry, err = inspectManifest(packageDir, d)
	} else {
		files.entry, err = inspectOpenClaw(packageDir, d)
	}
	return files, err
}

func inspectOpenClaw(packageDir string, d Descriptor) (string, error) {
	var manifest struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		OpenClaw struct {
			Extensions []string `json:"extensions"`
		} `json:"openclaw"`
	}
	raw, err := os.ReadFile(filepath.Join(packageDir, "package.json"))
	if err != nil {
		return "", err
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return "", err
	}
	if manifest.Name != d.Package || manifest.Version != d.Version || len(manifest.OpenClaw.Extensions) != 1 {
		return "", errors.New("渠道插件声明与安装目录不一致")
	}
	var plugin struct {
		ID       string   `json:"id"`
		Channels []string `json:"channels"`
	}
	raw, err = os.ReadFile(filepath.Join(packageDir, "openclaw.plugin.json"))
	if err != nil || json.Unmarshal(raw, &plugin) != nil || plugin.ID == "" {
		return "", errors.New("渠道插件 manifest 无效")
	}
	if !slices.Contains(plugin.Channels, d.ID) {
		return "", errors.New("渠道插件未声明目标渠道")
	}
	entry := filepath.Join(packageDir, manifest.OpenClaw.Extensions[0])
	if !withinDir(packageDir, entry) {
		return "", errors.New("插件入口越界")
	}
	resolved, err := filepath.EvalSymlinks(entry)
	if err != nil {
		return "", err
	}
	return checkedEntry(packageDir, resolved)
}

func (s *Store) Install(ctx context.Context, id string) error {
	return s.operate(ctx, id, "install", func(ctx context.Context) error {
		d, ok := s.Descriptor(id)
		if !ok {
			return errors.New("未知渠道插件")
		}
		if files, err := s.verified(d); err == nil {
			runtime, err := RuntimeDir()
			if err != nil {
				return err
			}
			if d.Format == "aicat" {
				return nil
			}
			return bindRuntime(files.dir, runtime)
		}
		if d.Source != "" {
			return s.updateSource(ctx, id, d)
		}
		return s.prepare(ctx, d)
	})
}

func (s *Store) Update(ctx context.Context, id string) error {
	return s.operate(ctx, id, "update", func(ctx context.Context) error {
		d, ok := s.Descriptor(id)
		if !ok {
			return errors.New("未知渠道插件")
		}
		if d.Source != "" {
			return s.updateSource(ctx, id, d)
		}
		installed, err := s.verified(d)
		if err != nil {
			return err
		}
		if installed.version == d.Version {
			return nil
		}
		return s.prepare(ctx, d)
	})
}

func (s *Store) Uninstall(ctx context.Context, id string) error {
	return s.operate(ctx, id, "uninstall", func(ctx context.Context) error {
		if err := s.stage(ctx, id, "removing"); err != nil {
			return err
		}
		if _, ok := s.Descriptor(id); !ok {
			return errors.New("未知渠道插件")
		}
		if err := os.Remove(filepath.Join(s.root(id), "current.json")); err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.RemoveAll(s.root(id))
	})
}

func (s *Store) prepare(ctx context.Context, d Descriptor) error {
	if !validVersion(d.Version) {
		return errors.New("渠道版本无效")
	}
	parent := s.root(d.ID)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	installed, err := s.installInto(ctx, d, stage, d.Version, d.ID)
	if err != nil {
		return err
	}
	return s.commitInstallation(ctx, d.ID, d.ID, stage, installed)
}

func (s *Store) installInto(ctx context.Context, d Descriptor, stage, dependency, operation string) (Installation, error) {
	runtime, err := RuntimeDir()
	if err != nil {
		return Installation{}, err
	}
	deps := map[string]string{d.Package: dependency}
	if d.Format != "aicat" {
		deps["openclaw"] = "file:" + filepath.Join(runtime, "shim")
	}
	pkg := map[string]any{"name": "aicat-channel-package", "private": true, "type": "module", "dependencies": deps}
	raw, _ := json.Marshal(pkg)
	if err = os.WriteFile(filepath.Join(stage, "package.json"), raw, 0600); err != nil {
		return Installation{}, err
	}
	installCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	args := []string{"install", "--ignore-scripts", "--save-text-lockfile", "--no-progress", "--registry", d.Registry}
	cmd := exec.CommandContext(installCtx, BunPath(runtime), args...)
	cmd.Dir = stage
	cmd.Env = append(RuntimeEnv(runtime, stage, os.TempDir()), "BUN_INSTALL_CACHE_DIR="+filepath.Join(s.home, "cache", "channel-packages"))
	if err := s.stage(ctx, operation, "downloading"); err != nil {
		return Installation{}, err
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(installCtx.Err(), context.DeadlineExceeded) {
			return Installation{}, errors.New("下载插件超时，请检查网络后重试（最长等待 3 分钟）")
		}
		if installCtx.Err() != nil {
			return Installation{}, fmt.Errorf("插件安装中断：%w", installCtx.Err())
		}
		detail := strings.TrimSpace(string(output))
		if strings.Contains(detail, "401") || strings.Contains(detail, "403") {
			return Installation{}, errors.New("插件安装失败：此来源或依赖需要认证或访问被拒绝，当前不支持安装凭据")
		}
		if len(detail) > 1500 {
			detail = detail[len(detail)-1500:]
		}
		return Installation{}, fmt.Errorf("插件安装失败（%v）：%s", err, detail)
	}
	if err = installCtx.Err(); err != nil {
		return Installation{}, err
	}
	if err := s.stage(ctx, operation, "verifying"); err != nil {
		return Installation{}, err
	}
	if _, err = inspect(stage, d); err != nil {
		return Installation{}, err
	}
	if d.Format != "aicat" {
		if err = bindRuntime(stage, runtime); err != nil {
			return Installation{}, err
		}
	}
	lock, err := os.ReadFile(filepath.Join(stage, "bun.lock"))
	if err != nil {
		return Installation{}, err
	}
	sum := sha256.Sum256(lock)
	return Installation{Package: d.Package, Version: d.Version, InstalledAt: time.Now().UTC().Format(time.RFC3339Nano), LockSHA256: hex.EncodeToString(sum[:])}, nil
}

func (s *Store) commitInstallation(ctx context.Context, id, operation, stage string, installed Installation) error {
	parent := s.root(id)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	raw, _ := json.Marshal(installed)
	var err error
	if err = os.WriteFile(filepath.Join(stage, "installation.json"), raw, 0600); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.stage(ctx, operation, "activating"); err != nil {
		return err
	}
	if err = replacePath(filepath.Join(parent, installationDirectory(installed)), stage); err != nil {
		return err
	}
	return fileio.WriteAtomic(filepath.Join(parent, "current.json"), raw)
}
