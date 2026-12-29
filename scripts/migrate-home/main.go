// Command migrate-home upgrades a stopped AICat data directory once.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/scripts/homemigration"
)

func main() {
	root := flag.String("home", "", "stopped AICat home (required)")
	check := flag.Bool("check", false, "convert and verify a temporary copy only")
	flag.Parse()
	if *root == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	path, err := filepath.Abs(*root)
	if err != nil {
		log.Fatal(err)
	}
	result, err := migrate(path, *check)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
}

func stopped(root string) error {
	if _, err := exec.LookPath("lsof"); err != nil {
		return nil
	}
	for _, file := range []string{filepath.Join(layout.Logs(root), "aicat.log"), filepath.Join(root, "rooms.db")} {
		if _, err := os.Stat(file); os.IsNotExist(err) {
			continue
		}
		if err := exec.Command("lsof", "-t", "--", file).Run(); err == nil {
			return fmt.Errorf("请先正常退出 AICat，文件仍在使用 %s", file)
		} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 {
			return err
		}
	}
	return nil
}

func migrate(root string, check bool) (string, error) {
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("invalid home %s", root)
	}
	if info, err := os.Lstat(layout.Config(root)); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("expected a regular aicat.yaml")
	}
	if layout.Check(root) == nil {
		return "目录已符合规范，无需迁移", nil
	}
	backup := root + ".before-layout"
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		return "", fmt.Errorf("备份路径已存在或不可用 %s", backup)
	}
	if err := stopped(root); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".aicat-layout-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err = homemigration.Copy(root, stage, false); err != nil {
		return "", err
	}
	if err = homemigration.Convert(stage); err != nil {
		return "", err
	}
	if check {
		return "迁移检查通过，原目录未改动", nil
	}
	if err = stopped(root); err != nil {
		return "", err
	}
	if err = os.Rename(root, backup); err != nil {
		return "", err
	}
	if err = os.Rename(stage, root); err != nil {
		return "", errors.Join(err, os.Rename(backup, root))
	}
	return "迁移完成，原目录保留在 " + backup, nil
}
