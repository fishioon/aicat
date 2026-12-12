package channelplugin

import (
	"os"
	"path/filepath"
	"runtime"
)

func BunPath(directory string) string {
	name := "bun"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(directory, name)
}

func RuntimeEnv(directory, home, temporary string) []string {
	env := []string{"HOME=" + home, "TMPDIR=" + temporary, "PATH=" + directory, "LANG=en_US.UTF-8"}
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home, "TEMP="+temporary, "TMP="+temporary,
			"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
		for _, key := range []string{"SystemRoot", "SystemDrive", "WINDIR", "PATHEXT"} {
			if value, ok := os.LookupEnv(key); ok {
				env = append(env, key+"="+value)
			}
		}
	}
	return env
}
