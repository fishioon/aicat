package agent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fishioon/aicat/internal/provider"
)

type accountDriver struct {
	testDriver
	list func(context.Context, Command, string) ([]Model, error)
}

func (d *accountDriver) ListModels(ctx context.Context, cmd Command, workspace string) ([]Model, error) {
	return d.list(ctx, cmd, workspace)
}

func TestNativeModelDiscovery(t *testing.T) {
	workspace := t.TempDir()
	cmd := Command{Command: "package-entry", Protocol: "native"}
	cached := []Model{{Model: "plan-model", DisplayName: "Account model", IsDefault: true}}
	failure := errors.New("sign in required")
	d := &accountDriver{}
	d.list = func(ctx context.Context, got Command, dir string) ([]Model, error) {
		if dir != workspace || got.Command != cmd.Command || got.Protocol != cmd.Protocol {
			t.Fatalf("unexpected discovery arguments: %v %q", got, dir)
		}
		return cached, ctx.Err()
	}
	r := New(Options{}, map[string]Definition{
		"account": {New: func(Runtime) Driver { return d }},
		"other":   {New: func(Runtime) Driver { return &testDriver{} }},
	})
	defer r.Close()

	models, err := r.listModels(t.Context(), "account", cmd, workspace)
	if err != nil || !slices.Equal(models, cached) {
		t.Fatalf("native models = %v, err = %v", models, err)
	}
	// A Room marks its preferred model without changing another Room's list.
	models[0].IsDefault = false
	if !cached[0].IsDefault {
		t.Fatal("Room preference changed the driver's model cache")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.listModels(ctx, "account", cmd, workspace); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	d.list = func(context.Context, Command, string) ([]Model, error) { return nil, failure }
	if _, err := r.listModels(t.Context(), "account", cmd, workspace); !errors.Is(err, failure) {
		t.Fatalf("lost native discovery failure: %v", err)
	}
	if _, err := r.listModels(t.Context(), "other", cmd, workspace); err == nil {
		t.Fatal("accepted a driver without a model source")
	}
}

func TestProviderModelDiscoverySkipsDriver(t *testing.T) {
	home := t.TempDir()
	store, err := provider.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Runtime: Runtime{Providers: store}}, map[string]Definition{
		"native": {New: func(Runtime) Driver { t.Fatal("initialized native driver"); return nil }},
	})
	defer r.Close()
	for _, protocol := range []string{"native", "acp"} {
		cmd := Command{Protocol: protocol, ModelAPI: "chat"}
		if models, err := r.listModels(t.Context(), "native", cmd, home); err != nil || len(models) != 0 {
			t.Fatalf("unexpected %s provider models %v, err = %v", protocol, models, err)
		}
	}
}
