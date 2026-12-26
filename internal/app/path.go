package app

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
)

// Only absolute directories are safe when a child runs in a Room workspace.
func validPathDir(dir string) bool {
	return filepath.IsAbs(dir) && !strings.ContainsAny(dir, "\x00"+string(os.PathListSeparator))
}

func initCommandPath(extra []string) error {
	if !slices.ContainsFunc(extra, validPathDir) {
		return nil
	}
	var dirs []string
	for _, dir := range slices.Concat(extra, filepath.SplitList(os.Getenv("PATH"))) {
		if validPathDir(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return os.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
}

func defaultCommandPaths() []string {
	var dirs []string
	if goruntime.GOOS == "windows" {
		dirs = []string{filepath.Join(os.Getenv("APPDATA"), "npm")}
	} else {
		home, _ := os.UserHomeDir()
		brew := "/home/linuxbrew/.linuxbrew/bin"
		if goruntime.GOOS == "darwin" {
			brew = "/opt/homebrew/bin"
		}
		dirs = []string{brew, "/usr/local/bin", filepath.Join(home, ".local", "bin")}
	}
	return slices.DeleteFunc(dirs, func(dir string) bool {
		info, err := os.Stat(dir)
		return !filepath.IsAbs(dir) || err != nil || !info.IsDir()
	})
}
