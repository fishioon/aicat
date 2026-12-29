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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
)

type Installation struct {
	Directory    string `json:"directory,omitempty"`
	SourceSHA256 string `json:"sourceSHA256,omitempty"`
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
	ModelAPI           string
}

type Resolved struct {
	ACP      *ACPLaunch
	Agent    *AgentManifest
	Version  string
	Entry    string
	Manifest *Manifest
}

type Store struct {
	AgentNetwork func(string) []string
	home         string
	mu           sync.Mutex
	operations   operationState
	statusMu     sync.Mutex
	statuses     map[string]Status
	checkedAt    time.Time
}

func New(home string) *Store { return &Store{home: home} }

func (s *Store) root(id string) string { return filepath.Join(layout.Plugins(s.home), id) }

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
			return inst, errors.New("请先安装插件")
		}
		return Installation{}, errors.New("插件安装记录无效，请重新安装")
	}
	if (d.ACP != nil && d.Version != inst.Version) || inst.Package != d.Package || !validVersion(inst.Version) || (inst.Directory != "" && (!strings.HasPrefix(inst.Directory, inst.Version+"-") || len(inst.Directory) > 200 || strings.Trim(inst.Directory, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.+_-") != "")) {
		return Installation{}, errors.New("插件安装记录无效，请重新安装")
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
				if files.agent != nil {
					st.ModelAPI = files.agent.ModelAPI
					st.ACP = files.runtimeACP(d)
				}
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
		return pluginFiles{}, errors.New("插件安装记录不一致，请重新安装")
	}
	hash, err := lockHash(dir)
	if err != nil {
		return pluginFiles{}, err
	}
	if hash != inst.LockSHA256 {
		return pluginFiles{}, errors.New("插件依赖锁已变更，请重新安装")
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
		return Resolved{}, errors.New("未知插件")
	}
	files, err := s.verified(d)
	if err != nil {
		return Resolved{}, err
	}
	if err := files.checkRuntime(d.Format); err != nil {
		return Resolved{}, err
	}
	res := Resolved{ACP: files.runtimeACP(d), Agent: files.agent, Entry: files.entry, Version: files.version}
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
			return errors.New("未知插件")
		}
		if files, err := s.verified(d); err == nil {
			rt, err := RuntimeDir()
			if err != nil || d.Format != "openclaw" {
				return err
			}
			return bindRuntime(files.dir, rt)
		}
		_, err := s.prepare(ctx, d, nil, nil)
		return err
	})
}

func (s *Store) Update(ctx context.Context, id string) error {
	return s.operate(ctx, id, "update", func(ctx context.Context) error {
		d, ok := s.Descriptor(id)
		if !ok {
			return errors.New("未知插件")
		}
		current, err := s.current(d)
		if err != nil {
			return err
		}
		if _, err = s.verifyFiles(d, current); err != nil {
			return err
		}
		_, err = s.prepare(ctx, d, &current, nil)
		return err
	})
}

func (s *Store) Uninstall(ctx context.Context, id string) error {
	return s.operate(ctx, id, "uninstall", func(ctx context.Context) error {
		if err := s.stage(ctx, id, "removing"); err != nil {
			return err
		}
		catalogMu.Lock()
		defer catalogMu.Unlock()
		all, added, err := s.readCatalog()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(all, func(d Descriptor) bool { return d.ID == id }) {
			return errors.New("未知插件")
		}
		if err := os.Remove(filepath.Join(s.root(id), "current.json")); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.RemoveAll(s.root(id)); err != nil {
			return err
		}
		return s.removeSource(added, id)
	})
}

func (s *Store) prepare(ctx context.Context, d Descriptor, current *Installation, guard func(Descriptor) error) (Descriptor, error) {
	op, parent, prefix := d.ID, s.root(d.ID), ".install-"
	if d.Source != "" {
		parent, prefix = layout.Plugins(s.home), ".source-"
	}
	if guard != nil {
		op = SourceOperationID
	}
	timeout := 3 * time.Minute
	if d.Format == AgentFormat || d.trustedDependency() != "" {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := os.MkdirAll(parent, 0700); err != nil {
		return Descriptor{}, err
	}
	stage, err := os.MkdirTemp(parent, prefix)
	if err != nil {
		return Descriptor{}, err
	}
	defer os.RemoveAll(stage)
	if err = s.stage(ctx, op, "downloading"); err != nil {
		return Descriptor{}, err
	}
	if d.ACP != nil && current != nil {
		d, err = resolveACP(ctx, d.Source, "", &d)
		if err != nil {
			return Descriptor{}, err
		}
	}
	// Snapshot the user's choice once for both resolution and installation.
	cfg, err := config.Load(s.home)
	if err != nil {
		return Descriptor{}, err
	}
	install := installer{Store: s, registry: d.DownloadRegistry(cfg.NPMRegistry)}
	// Registry releases are pinned. Legacy locks can point to a temporary archive.
	if current == nil || d.ACP != nil || (d.Source == "" && d.Format == AgentFormat && d.Version != "") || (d.Source != "" && (current.SourceSHA256 != "" || current.Directory == "")) {
		err = install.addPackage(ctx, stage, d)
	} else {
		err = install.updatePackage(ctx, stage, d, *current)
	}
	if err != nil {
		return Descriptor{}, err
	}
	if err = s.stage(ctx, op, "verifying"); err != nil {
		return Descriptor{}, err
	}
	if d.Source != "" {
		next := d
		if d.ACP == nil {
			next, err = sourceDescriptor(stage, d.Source, d.Registry)
			if err != nil {
				return Descriptor{}, err
			}
			if name := d.trustedDependency(); name != "" && name != next.Package {
				return Descriptor{}, errors.New("安装包与指定的 npm 包名不符")
			}
		}
		if guard != nil {
			if err = guard(next); err != nil {
				return Descriptor{}, err
			}
		} else if next.ID != d.ID || next.Package != d.Package || next.Format != d.Format {
			return Descriptor{}, errors.New("安装来源中的扩展身份已改变")
		}
		d = next
	}
	installed, err := s.inspectInstallation(ctx, stage, d)
	if err != nil {
		return Descriptor{}, err
	}
	if _, native := d.nativeAgent(); native && current != nil && current.Version == installed.Version {
		return d, errUnchanged
	}
	if d.Source != "" || d.Format == AgentFormat {
		installed.Directory = installed.Version + "-" + strings.TrimPrefix(filepath.Base(stage), prefix)
	}
	if d.Format == "openclaw" {
		rt, err := RuntimeDir()
		if err != nil {
			return Descriptor{}, err
		}
		if err = bindRuntime(stage, rt); err != nil {
			return Descriptor{}, err
		}
	}
	return d, s.commitInstallation(ctx, d, op, stage, installed)
}

func (d Descriptor) npmTarget() string {
	if d.Version == "" {
		return d.Package + "@latest"
	}
	return d.Package + "@" + d.Version
}

func writeProject(stage string, d Descriptor) error {
	deps := map[string]string{}
	if d.Source == "" && d.Format == "openclaw" {
		rt, err := RuntimeDir()
		if err != nil {
			return err
		}
		deps["openclaw"] = "file:" + filepath.Join(rt, "shim")
	}
	project := map[string]any{"name": "aicat-extension-package", "private": true, "type": "module", "dependencies": deps}
	if name := d.trustedDependency(); name != "" {
		// Recreate the trusted root on every update. Never inherit scripts
		// or additional trusted package names from the previous installation.
		spec := d.Source
		if spec == "" {
			spec = d.npmTarget()
		}
		selector := strings.TrimPrefix(spec, name)
		if selector == "" {
			selector = "@latest"
		}
		deps[name] = selector[1:]
		project["trustedDependencies"] = []string{name}
	}
	raw, _ := json.Marshal(project)
	return os.WriteFile(filepath.Join(stage, "package.json"), raw, 0600)
}

type installer struct {
	*Store
	registry string
}

func (s installer) addPackage(ctx context.Context, stage string, d Descriptor) error {
	if err := writeProject(stage, d); err != nil {
		return err
	}
	if d.trustedDependency() != "" {
		return s.bun(ctx, stage, d, "install")
	}
	if d.ACP != nil {
		return s.bun(ctx, stage, d, "add", "--exact", d.npmTarget())
	}
	if d.Source == "" {
		return s.bun(ctx, stage, d, "add", d.npmTarget())
	}
	err := s.bun(ctx, stage, d, "add", d.Source)
	if repo := githubRepo.FindStringSubmatch(d.Source); err != nil && repo != nil && strings.Contains(err.Error(), "404") {
		d.Source = "git+ssh://git@github.com/" + strings.TrimSuffix(repo[1], ".git") + ".git" + repo[2]
		return s.bun(ctx, stage, d, "add", d.Source)
	}
	return err
}

func (s installer) updatePackage(ctx context.Context, stage string, d Descriptor, current Installation) error {
	dir := filepath.Join(s.root(d.ID), installDir(current))
	files := []string{"bun.lock", "package.json"}
	if d.trustedDependency() != "" {
		if err := writeProject(stage, d); err != nil {
			return err
		}
		files = []string{"bun.lock"}
	}
	for _, name := range files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(stage, name), b, 0600); err != nil {
			return err
		}
	}
	target := d.Package
	if d.Source == "" {
		target = d.npmTarget()
	}
	if err := s.bun(ctx, stage, d, "update", "--lockfile-only", target); err != nil {
		return err
	}
	hash, err := lockHash(stage)
	if err != nil {
		return err
	}
	// Bun locks a local directory by path, not by its contents.
	if hash == current.LockSHA256 {
		if info, err := os.Stat(strings.TrimPrefix(d.Source, "file:")); err != nil || !info.IsDir() {
			return errUnchanged
		}
	}
	return s.bun(ctx, stage, d, "install", "--frozen-lockfile")
}

func (s installer) bun(ctx context.Context, stage string, d Descriptor, args ...string) error {
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	if d.trustedDependency() == "" || args[0] == "update" {
		args = append(args, "--ignore-scripts")
	}
	args = append(args, "--no-env-file", "--save-text-lockfile", "--no-progress", "--registry", s.registry)
	cmd := exec.CommandContext(ctx, BunPath(rt), args...)
	cmd.Dir = stage
	cmd.WaitDelay = 2 * time.Second
	var env []string
	// Only a Git install needs the user's credential helper or SSH agent. Never pass these to the channel runtime.
	if (args[0] != "add" && githubRepo.MatchString(d.Source)) || strings.HasPrefix(d.Source, "git+") || strings.HasPrefix(d.Source, "git@") || strings.HasPrefix(d.Source, "git://") {
		search := rt
		if path := os.Getenv("PATH"); path != "" {
			search += string(os.PathListSeparator) + path
		}
		if useUserGitCredentials {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			env = append(RuntimeEnv(search, home, os.TempDir()), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -oBatchMode=yes -oStrictHostKeyChecking=yes", "GIT_ALLOW_PROTOCOL=ssh:https:git")
			for _, key := range []string{"SSH_AUTH_SOCK", "XDG_CONFIG_HOME", "GH_CONFIG_DIR"} {
				if value := os.Getenv(key); value != "" {
					env = append(env, key+"="+value)
				}
			}
		} else {
			env = append(RuntimeEnv(search, stage, os.TempDir()), "GIT_ALLOW_PROTOCOL=https:git")
		}
	} else {
		env = RuntimeEnv(rt, stage, os.TempDir())
	}
	cmd.Env = append(env, "BUN_INSTALL_CACHE_DIR="+filepath.Join(layout.Cache(s.home), "channel-packages"))
	output, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("下载插件超时，请检查网络后重试")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if strings.Contains(d.Source, "?") {
			return errors.New("插件安装失败，请检查下载链接或访问权限")
		}
		if len(detail) > 1500 {
			detail = detail[len(detail)-1500:]
		}
		return fmt.Errorf("插件安装失败（%v）：%s", err, detail)
	}
	return nil
}

func lockHash(dir string) (string, error) {
	lock, err := os.ReadFile(filepath.Join(dir, "bun.lock"))
	if err != nil {
		return "", errors.New("插件依赖锁缺失，请重新安装")
	}
	sum := sha256.Sum256(lock)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Store) inspectInstallation(ctx context.Context, stage string, d Descriptor) (Installation, error) {
	files, err := inspect(stage, d)
	if err != nil {
		return Installation{}, err
	}
	var network []string
	if d.Format == AgentFormat && s.AgentNetwork != nil {
		network = s.AgentNetwork(d.ID)
	}
	if spec, native := d.nativeAgent(); native {
		err = verifyAgentVersion(ctx, stage, files, spec, network)
	} else if d.Format == AgentFormat && d.ACP != nil {
		if err = probeACP(ctx, files, d, network); err == nil {
			err = os.MkdirAll(layout.Account(s.home, d.ID), 0700)
		}
	}
	if err != nil {
		return Installation{}, err
	}
	hash, err := lockHash(stage)
	if err != nil {
		return Installation{}, err
	}
	return Installation{Package: d.Package, Version: files.version, InstalledAt: time.Now().UTC().Format(time.RFC3339Nano), LockSHA256: hash}, nil
}

func (s *Store) commitInstallation(ctx context.Context, d Descriptor, operation, stage string, installed Installation) error {
	parent := s.root(d.ID)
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
	current := filepath.Join(parent, "current.json")
	previous, err := os.ReadFile(current)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := replacePath(filepath.Join(parent, installDir(installed)), stage); err != nil {
		return err
	}
	if err := fileio.ReplaceSynced(current, raw); err != nil {
		return err
	}
	if d.Source != "" {
		if err := s.register(d, true); err != nil {
			if previous == nil {
				return errors.Join(err, os.Remove(current))
			}
			return errors.Join(err, fileio.WriteAtomic(current, previous))
		}
	}
	return fileio.SyncDir(parent)
}
