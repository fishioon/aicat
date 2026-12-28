package channelplugin

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

func BunPath(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "bun.exe")
	}
	return filepath.Join(dir, "bun")
}

func RuntimeEnv(searchPath, home, tmp string) []string {
	env := []string{"HOME=" + home, "TMPDIR=" + tmp, "PATH=" + searchPath, "LANG=en_US.UTF-8"}
	if !useUserGitCredentials {
		env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0",
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0=")
	}
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home, "TEMP="+tmp, "TMP="+tmp, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
		for _, k := range []string{"SystemRoot", "SystemDrive", "WINDIR", "PATHEXT"} {
			if v, ok := os.LookupEnv(k); ok {
				env = append(env, k+"="+v)
			}
		}
	}
	return env
}

// AgentEnvironment replaces inherited proxy settings, including lowercase aliases.
func AgentEnvironment(env, network []string) []string {
	if len(network) == 0 {
		return env
	}
	env = slices.DeleteFunc(env, func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS", "NODE_USE_ENV_PROXY", "CODEX_CA_CERTIFICATE":
			return true
		}
		return false
	})
	for _, pair := range network {
		name, raw, _ := strings.Cut(pair, "=")
		if !strings.EqualFold(name, "HTTP_PROXY") && !strings.EqualFold(name, "HTTPS_PROXY") {
			continue
		}
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "http" && u.Host != "" && u.User.Username() == "aicat" {
			env = skipProxyCredential(env, u.Host)
			break
		}
	}
	return append(env, network...)
}

// Git approves proxy credentials after a successful request. Append a reset
// scoped to the temporary proxy identity, leaving repository helpers intact.
func skipProxyCredential(env []string, host string) []string {
	count, pos := 0, -1
	for i, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		if strings.EqualFold(name, "GIT_CONFIG_COUNT") {
			n, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return env
			}
			count, pos = int(n), i
		}
	}
	if pos == -1 {
		pos = len(env)
		env = append(env, "")
	}
	env[pos] = "GIT_CONFIG_COUNT=" + strconv.Itoa(count+1)
	index := strconv.Itoa(count)
	return append(env, "GIT_CONFIG_KEY_"+index+"=credential.http://aicat@"+host+".helper", "GIT_CONFIG_VALUE_"+index+"=")
}

func RuntimeDir() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "MacOS" {
		return filepath.Join(filepath.Dir(dir), "Resources", "channel-host"), nil
	}
	return filepath.Join(dir, "channel-host"), nil
}

func (files pluginFiles) checkRuntime(format string) error {
	if format != "openclaw" {
		return nil
	}
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	if !runtimeBound(files.dir, rt) {
		return errors.New("渠道兼容层需要更新，请重新安装")
	}
	return nil
}

func (s *Store) RefreshRuntime(id string) error {
	d, ok := s.Descriptor(id)
	if !ok || d.Format != "openclaw" {
		return nil
	}
	files, err := s.verified(d)
	if err != nil {
		return nil
	}
	rt, err := RuntimeDir()
	if err != nil {
		return err
	}
	return bindRuntime(files.dir, rt)
}

func runtimeBound(dir, directory string) bool {
	target := filepath.Join(directory, "shim")
	if runtime.GOOS == "windows" {
		for _, name := range []string{"package.json", "sdk.mjs", "text.mjs"} {
			want, e1 := os.ReadFile(filepath.Join(target, name))
			got, e2 := os.ReadFile(filepath.Join(dir, "node_modules", "openclaw", name))
			if e1 != nil || e2 != nil || !bytes.Equal(got, want) {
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
	shim := filepath.Join(directory, "shim")
	if _, err := os.Stat(filepath.Join(shim, "package.json")); err != nil {
		return err
	}
	modules := filepath.Join(dir, "node_modules")
	link := filepath.Join(modules, ".openclaw-next")
	_ = os.RemoveAll(link)
	var err error
	if runtime.GOOS == "windows" {
		err = os.CopyFS(link, os.DirFS(shim))
	} else {
		err = os.Symlink(shim, link)
	}
	if err != nil {
		return err
	}
	defer os.RemoveAll(link)
	return replacePath(filepath.Join(modules, "openclaw"), link)
}
