package extension

import (
	"testing"

	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

func TestNativeAgentRegistrations(t *testing.T) {
	drivers := nativeDrivers()
	for _, pkg := range agentcatalog.Packages() {
		if pkg.Protocol == "acp" {
			if drivers[pkg.ID].ConfigureGateway == nil || drivers[pkg.ID].New != nil || pkg.ModelAPI == "" || drivers[pkg.ID].Account != nil {
				t.Fatalf("invalid gateway ACP package %q", pkg.ID)
			}
			delete(drivers, pkg.ID)
			continue
		}
		if pkg.Protocol == "" || drivers[pkg.ID].New == nil {
			t.Fatalf("no unique native driver for %q with protocol %q", pkg.ID, pkg.Protocol)
		}
		account := drivers[pkg.ID].Account
		if account != nil && (account.ID == "" || account.Name == "" || account.Login == nil || account.Logout == nil) {
			t.Errorf("account capability mismatch for %q", pkg.ID)
		}
		delete(drivers, pkg.ID)
	}
	for id := range drivers {
		t.Errorf("native driver %q has no trusted package", id)
	}
}
