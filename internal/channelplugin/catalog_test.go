//go:build !e2e

package channelplugin

import (
	"strings"
	"testing"
)

func TestUninstallRestoresRecommendedSource(t *testing.T) {
	for _, d := range Catalog {
		if _, native := d.nativeAgent(); native {
			continue
		}
		if d.Version != "" || d.Source == "" || strings.Contains(d.Source, "#") {
			t.Fatalf("%s must follow the repository default branch", d.ID)
		}
		s := New(t.TempDir())
		custom := d
		custom.Source, custom.Version = d.Source+"#release", "1.0.0"
		if err := s.register(custom, true); err != nil {
			t.Fatal(err)
		}
		if err := s.Uninstall(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
		if got, ok := s.Descriptor(d.ID); !ok || got != d {
			t.Fatalf("%s: expected recommended source after uninstall, got %+v", d.ID, got)
		}
	}
}
