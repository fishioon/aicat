package app

import (
	"os"
	"path/filepath"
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
