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

func TestAutoProviderSelection(t *testing.T) {
	home := t.TempDir()
	for name, content := range map[string]string{
		"providers.json":       `{"providers":[{"id":"fixture","name":"Test","enabled":["gpt-image-test","wrong","first","next"]}]}`,
		"provider-models.json": `{"fixture":{"models":[{"id":"disabled"},{"id":"gpt-image-test"},{"id":"wrong","apis":["chat"]},{"id":"first","apis":["responses"]},{"id":"next"}]}}`,
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := provider.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Options{Runtime: Runtime{Providers: store}}, nil)
	defer r.Close()
	id := config.DefaultMessageAgent
	check := func(s config.Extension, want string) {
		t.Helper()
		cfg := config.Config{Extensions: map[string]config.Extension{id: s}}
		r.ResolveModelDefaults(&cfg)
		if got := cfg.Extensions[id].DefaultModel; got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	check(config.Extension{}, "")
	check(config.Extension{AutoProvider: "@chatgpt", AccountSession: "signed-in"}, "")
	check(config.Extension{DefaultModel: "fixture/disabled"}, "fixture/disabled")
	check(config.Extension{AutoProvider: "fixture"}, "fixture/first")
	if err = store.SetEnabled("fixture", []string{"next"}); err != nil {
		t.Fatal(err)
	}
	check(config.Extension{AutoProvider: "fixture"}, "fixture/next")
	if err = store.SetEnabled("fixture", nil); err != nil {
		t.Fatal(err)
	}
	check(config.Extension{AutoProvider: "fixture"}, "")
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
	id := config.DefaultMessageAgent
	r.rememberModels(id, []Model{{Model: "first"}, {Model: "same", IsDefault: true}})
	s := config.Extension{AccountSession: "linked", AutoProvider: "@chatgpt"}
	models := r.Models(id, "responses", s)
	if len(models) != 3 || models[1].Model != "@chatgpt/same" || !models[1].IsDefault || models[2].Model != "chatgpt/same" || models[2].IsDefault {
		t.Fatalf("mixed catalog: %+v", models)
	}
	s.AccountEnabled = &[]string{}
	if got := r.Models(id, "responses", s); len(got) != 1 || got[0].IsDefault {
		t.Fatalf("automatic billing fallback: %+v", got)
	}
	s.AccountEnabled = nil
	s.Provider = "chatgpt"
	s.AutoProvider = "chatgpt"
	if got := r.Models(id, "responses", s); len(got) != 1 || !got[0].IsDefault || got[0].Model != "chatgpt/same" {
		t.Fatalf("API scope: %+v", got)
	}
	s.Provider = "@chatgpt"
	s.AccountSession = ""
	if got := r.Models(id, "responses", s); len(got) != 0 {
		t.Fatalf("signed out: %+v", got)
	}
}

func TestAccountSharing(t *testing.T) {
	home := t.TempDir()
	id := config.DefaultMessageAgent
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
	must(config.SetAccountModels(home, id, []string{"beta"}))
	for _, api := range []string{"chat", "responses", "anthropic"} {
		got := r.Models("packaged", api, config.Extension{})
		if len(got) != 1 || got[0].Model != "@chatgpt/beta" {
			t.Fatal(api, got)
		}
	}
	if len(r.Models("packaged", "chat", config.Extension{Provider: "other"})) != 0 || len(r.SharedModels("unknown")) != 0 {
		t.Fatal("ignored scope or API")
	}
	cfg, err := config.Load(home)
	must(err)
	if got := r.Models(id, "responses", cfg.Extensions[id]); len(got) != 1 {
		t.Fatal("duplicate", got)
	}
	must(config.SetAccountShared(home, id, false))
	if len(r.SharedModels("")) != 0 || len(r.Models(id, "responses", cfg.Extensions[id])) != 1 {
		t.Fatal("remove must keep owning Agent")
	}
}
