//go:build !nogui && !e2e

package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"

	"github.com/egoist/mygo"
)

func desktopPreview(*Desktop) (func(), error)           { return func() {}, nil }
func automationMenus(*application) []*mygo.MenuItem     { return nil }
func backgroundRun() bool                               { return false }
func trayMotionObserver(*application) func(int, uint64) { return nil }
func chooseCertificateExport(w *mygo.Window) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	if info, e := os.Stat(dir); e != nil || !info.IsDir() {
		dir = home
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: w, Title: tr("导出根证书"), DefaultPath: filepath.Join(dir, "aicat-root-ca.pem"), ButtonLabel: tr("导出"), Filters: []mygo.FileFilter{{Name: tr("公开证书"), Extensions: []string{"pem"}}}})
}

func openCertificateKeychain() error {
	if goruntime.GOOS != "darwin" {
		return errors.New("当前平台不支持 macOS 钥匙串")
	}
	return exec.Command("/usr/bin/open", "-b", "com.apple.keychainaccess").Run()
}

func openAccessibility() error {
	if goruntime.GOOS != "darwin" {
		return errors.New("当前平台不支持 macOS 辅助功能设置")
	}
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")
}

func openFilesAndFolders() error {
	if goruntime.GOOS != "darwin" {
		return errors.New("当前平台不支持 macOS 文件与文件夹设置")
	}
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders")
}

func chooseTrafficExport(w *mygo.Window) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: w, Title: tr("导出记录"), DefaultPath: "aicat-traffic.json", Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}})
}
