package extension

import (
	"testing"

	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

func TestNativeAgentRegistrations(t *testing.T) {
	drivers := nativeDrivers()
	for _, pkg := range agentcatalog.Packages() {
		if pkg.Protocol == "" || pkg.Protocol == "acp" || drivers[pkg.ID].New == nil {
			t.Fatalf("no unique native driver for %q with protocol %q", pkg.ID, pkg.Protocol)
		}
		delete(drivers, pkg.ID)
	}
	for id := range drivers {
		t.Errorf("native driver %q has no trusted package", id)
	}
}
