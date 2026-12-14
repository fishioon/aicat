package channelplugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
)

type Installation struct {
	Directory    string `json:"directory,omitempty"`
	SourceSHA256 string `json:"sourceSHA256,omitempty"`
	Revision     string `json:"revision,omitempty"`
	Package      string `json:"package"`
	Version      string `json:"version"`
	InstalledAt  string `json:"installedAt"`
	LockSHA256   string `json:"lockSHA256"`
}

type Status struct {
	Descriptor
	InstalledVersion   string
	Present, Installed bool
	Manifest           Manifest
}

type Resolved struct {
	Version  string
	Entry    string
	Manifest *Manifest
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

func (s *Store) root(id string) string { return filepath.Join(s.home, "extensions", id) }

func installDir(i Installation) string {
	if i.Directory != "" {
		return i.Directory
	}
	return i.Version
}

func (s *Store) current(d Descriptor) (Installation, error) {
	var inst Installation
	if err := kit.ReadJSON(filepath.Join(s.root(d.ID), "current.json"), &inst); err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return inst, errors.New("请先安装渠道插件")
		}
		return Installation{}, errors.New("渠道安装记录无效，请重新安装")
	}
	if inst.Package != d.Package || !validVersion(inst.Version) || (inst.Directory != "" && (!strings.HasPrefix(inst.Directory, inst.Version+"-") || len(inst.Directory) > 200 || strings.Trim(inst.Directory, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.+_-") != "")) {
		return Installation{}, errors.New("渠道安装记录无效，请重新安装")
	}
	return inst, nil
}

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
		st := Status{Descriptor: d, Present: err == nil}
		if cur, err := s.current(d); err == nil {
			st.InstalledVersion = cur.Version
			if files, err := s.verifyFiles(d, cur); err == nil && files.checkRuntime(d.Format) == nil {
				st.Installed, st.Manifest = true, files.manifest
			}
		}
		out[d.ID] = st
	}
	s.statuses, s.checkedAt = out, time.Now()
	return out
}

func (s *Store) invalidateStatuses() { s.statusMu.Lock(); s.statuses = nil; s.statusMu.Unlock() }

func (s *Store) verified(d Descriptor) (pluginFiles, error) {
	inst, err := s.current(d)
	if err != nil {
		return pluginFiles{}, err
	}
	return s.verifyFiles(d, inst)
}

func (s *Store) verifyFiles(d Descriptor, inst Installation) (pluginFiles, error) {
	dir := filepath.Join(s.root(d.ID), installDir(inst))
	var stamp Installation
	if kit.ReadJSON(filepath.Join(dir, "installation.json"), &stamp) != nil || stamp != inst {
		return pluginFiles{}, errors.New("渠道插件安装记录不一致，请重新安装")
	}
	lock, err := os.ReadFile(filepath.Join(dir, "bun.lock"))
	if err != nil {
		return pluginFiles{}, errors.New("渠道插件依赖锁缺失，请重新安装")
	}
	if sum := sha256.Sum256(lock); inst.LockSHA256 != hex.EncodeToString(sum[:]) {
		return pluginFiles{}, errors.New("渠道插件依赖锁已变更，请重新安装")
	}
	d.Version = inst.Version
	return inspect(dir, d)
}

func (s *Store) Manifest(id string) (Manifest, error) {
	d, ok := s.Descriptor(id)
	if !ok || d.Format != "aicat" {
		return Manifest{}, errors.New("不是 aicat 渠道包")
	}
	files, err := s.verified(d)
	return files.manifest, err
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
	res := Resolved{Entry: files.entry, Version: files.version}
	if d.Format == "aicat" {
		res.Manifest = &files.manifest
	}
	return res, nil
}

func replacePath(target, next string) error {
	parent, backup := filepath.Dir(target), ""
	if _, err := os.Lstat(target); err == nil {
		if backup, err = os.MkdirTemp(parent, ".replaced-"); err != nil {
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

func (s *Store) Install(ctx context.Context, id string) error {
	return s.operate(ctx, id, "install", func(ctx context.Context) error {
		d, ok := s.Descriptor(id)
		if !ok {
			return errors.New("未知渠道插件")
		}
		if files, err := s.verified(d); err == nil {
			rt, err := RuntimeDir()
			if err != nil || d.Format == "aicat" {
				return err
			}
			return bindRuntime(files.dir, rt)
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
		if err != nil || installed.version == d.Version {
			return err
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
	rt, err := RuntimeDir()
	if err != nil {
		return Installation{}, err
	}
	deps := map[string]string{d.Package: dependency}
	if d.Format != "aicat" {
		deps["openclaw"] = "file:" + filepath.Join(rt, "shim")
	}
	raw, _ := json.Marshal(map[string]any{"name": "aicat-channel-package", "private": true, "type": "module", "dependencies": deps})
	if err = os.WriteFile(filepath.Join(stage, "package.json"), raw, 0600); err != nil {
		return Installation{}, err
	}
	installCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(installCtx, BunPath(rt), "install", "--ignore-scripts", "--save-text-lockfile", "--no-progress", "--registry", d.Registry)
	cmd.Dir, cmd.Env = stage, append(RuntimeEnv(rt, stage, os.TempDir()), "BUN_INSTALL_CACHE_DIR="+filepath.Join(s.home, "cache", "channel-packages"))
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
	if err = s.stage(ctx, operation, "verifying"); err != nil {
		return Installation{}, err
	}
	if _, err = inspect(stage, d); err != nil {
		return Installation{}, err
	}
	if d.Format != "aicat" {
		if err = bindRuntime(stage, rt); err != nil {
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
	if err := os.WriteFile(filepath.Join(stage, "installation.json"), raw, 0600); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.stage(ctx, operation, "activating"); err != nil {
		return err
	}
	if err := replacePath(filepath.Join(parent, installDir(installed)), stage); err != nil {
		return err
	}
	return fileio.WriteAtomic(filepath.Join(parent, "current.json"), raw)
}
