package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentRequiresInstalledPackage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", home)
	if err := os.WriteFile(filepath.Join(home, "sample"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{Runtime: Runtime{Home: home}}, nil).resolveCommand("sample"); err == nil {
		t.Fatal("used PATH without an installed Agent")
	}
}

func TestActiveAgentUninstall(t *testing.T) {
	runner := New(Options{}, nil)
	defer runner.Close()
	release := runner.acquire("example")
	removed := false
	remove := func() error { removed = true; return nil }
	if runner.UninstallAgent("example", remove) == nil || removed {
		t.Fatal("removed a running Agent")
	}
	release()
	if err := runner.UninstallAgent("example", remove); err != nil || !removed {
		t.Fatal("could not remove an idle Agent", err)
	}
}

type testDriver struct {
	Driver
	closed int
}

func (d *testDriver) Close() { d.closed++ }

func TestReloadAfterLastSession(t *testing.T) {
	created := 0
	newDriver := func(Runtime) Driver { created++; return &testDriver{} }
	r := New(Options{}, map[string]Definition{"native": {New: newDriver}})
	defer r.Close()
	cmd := Command{Protocol: "native"}
	if _, _, err := r.driver("unregistered", cmd); err == nil {
		t.Fatal("unregistered native driver accepted")
	}
	if _, _, err := r.driver("other", Command{Protocol: "acp"}); err != nil || created != 0 {
		t.Fatal("ACP initialized an unrelated driver", err)
	}
	first, second := r.acquire("native"), r.acquire("native")
	d, _, err := r.driver("native", cmd)
	if err != nil {
		t.Fatal(err)
	}
	r.Reload("native")
	first()
	first()
	if d.(*testDriver).closed != 0 {
		t.Fatal("running session interrupted")
	}
	second()
	if d.(*testDriver).closed != 1 {
		t.Fatal("old driver was not closed exactly once")
	}
	next, _, err := r.driver("native", cmd)
	if err != nil || next == d || created != 2 {
		t.Fatal("driver not recreated on demand", err)
	}
	if err := r.UninstallAgent("native", func() error { return nil }); err != nil || next.(*testDriver).closed != 1 {
		t.Fatal("uninstall did not release the driver", err)
	}
}
