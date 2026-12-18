package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommandPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	first, second, base := t.TempDir(), filepath.Join(t.TempDir(), "custom bin"), t.TempDir()
	inherited := base + sep + first + sep + base
	t.Setenv("PATH", inherited)
	if err := initCommandPath(nil); err != nil || os.Getenv("PATH") != inherited {
		t.Fatalf("inherited PATH changed: %q (%v)", os.Getenv("PATH"), err)
	}
	extra := []string{first, second, first, "", ".", "relative", first + sep + second, base + "\x00"}
	if err := initCommandPath(extra); err != nil {
		t.Fatal(err)
	}
	if got, want := os.Getenv("PATH"), first+sep+second+sep+base; got != want {
		t.Fatalf("PATH = %q, want %q", got, want)
	}
}
