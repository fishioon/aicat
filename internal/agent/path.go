package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

func agentBinDirs() []string {
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/sbin", "/usr/local/sbin")
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

func appendAgentPath(cmd *exec.Cmd, dirs []string) {
	env := cmd.Environ()
	var search []string
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && (key == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(key, "PATH")) {
			search = filepath.SplitList(value)
			break
		}
	}
	for _, dir := range dirs {
		if !slices.Contains(search, dir) {
			search = append(search, dir)
		}
	}
	cmd.Env = append(env, "PATH="+strings.Join(search, string(os.PathListSeparator)))
}
