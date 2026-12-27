package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fishioon/aicat/internal/config"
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

func TestProviderModelNames(t *testing.T) {
	got := ProviderModels([]provider.ChatModel{
		{Provider: "netcat", ProviderName: "Netcat", Model: provider.Model{ID: "model-id", Name: "Readable Name"}},
		{Provider: "a", ProviderName: "Other", Model: provider.Model{ID: "first", Name: "Duplicate"}},
		{Provider: "b", ProviderName: "Other", Model: provider.Model{ID: "second", Name: "Duplicate"}},
	})
	want := []Model{
		{Model: "netcat/model-id", DisplayName: "Readable Name · Netcat"},
		{Model: "a/first", DisplayName: "Duplicate · Other (a/first)"},
		{Model: "b/second", DisplayName: "Duplicate · Other (b/second)"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("provider labels: %v", got)
	}
}

func TestSubscriptionAndAPICatalog(t *testing.T) {
	home := t.TempDir()
	for name, data := range map[string]string{
		"providers.json":       `{"providers":[{"id":"chatgpt","name":"API"}]}`,
		"provider-models.json": `{"chatgpt":{"models":[{"id":"same"}]}}`,
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := provider.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Runtime: Runtime{Providers: store}}, nil)
	defer r.Close()
	id := "codex"
	r.rememberModels(id, []Model{{Model: "first"}, {Model: "same", IsDefault: true}})
	s := config.Extension{AccountSession: "linked", DefaultModel: "@chatgpt/same"}
	models := r.Models(id, "responses", s)
	if len(models) != 3 || models[1].Model != "@chatgpt/same" || !models[1].IsDefault || models[2].Model != "chatgpt/same" || models[2].IsDefault {
		t.Fatalf("mixed catalog: %+v", models)
	}
	s.AccountDisabled = []string{"same"}
	s.AccountShared = true
	if got := r.Models(id, "responses", s); len(got) != 2 || got[0].IsDefault || got[1].IsDefault {
		t.Fatal("changed billing source", got)
	}
	s.AccountShared = false
	if got := r.Models(id, "responses", s); len(got) != 3 || !got[1].IsDefault {
		t.Fatal("private account still restricted", got)
	}
	s.AccountSession = ""
	if got := r.Models(id, "responses", s); len(got) != 1 || got[0].IsDefault {
		t.Fatal("signed out", got)
	}
}

func TestAccountSharing(t *testing.T) {
	home := t.TempDir()
	id := "codex"
	r := New(Options{Runtime: Runtime{Home: home}}, nil)
	defer r.Close()
	r.rememberModels(id, []Model{{Model: "alpha"}, {Model: "beta"}})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte("extensions:\n  codex:\n    accountSession: linked\n    accountListed: true\n"), 0600))
	if len(r.SharedModels("")) != 0 {
		t.Fatal("old membership granted access")
	}
	must(config.SetAccountShared(home, id, true))
	must(config.SetAccountDisabled(home, id, []string{"alpha"}))
	for _, api := range []string{"chat", "responses", "anthropic"} {
		got := r.Models("packaged", api, config.Extension{})
		if len(got) != 1 || got[0].Model != "@chatgpt/beta" {
			t.Fatal(api, got)
		}
	}
	if len(r.SharedModels("unknown")) != 0 {
		t.Fatal("ignored API")
	}
	cfg, err := config.Load(home)
	must(err)
	if got := r.Models(id, "responses", cfg.Extensions[id]); len(got) != 1 {
		t.Fatal("duplicate", got)
	}
	r.rememberModels(id, []Model{{Model: "alpha"}, {Model: "beta"}, {Model: "new"}})
	if got := r.SharedModels("chat"); len(got) != 2 || got[0].ID != "beta" || got[1].ID != "new" {
		t.Fatal("new models should be enabled and previous exclusions retained", got)
	}
	must(config.SetAccountShared(home, id, false))
	cfg, err = config.Load(home)
	must(err)
	if len(r.SharedModels("")) != 0 || len(r.Models(id, "responses", cfg.Extensions[id])) != 3 {
		t.Fatal("remove must keep owning Agent")
	}
}
