package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fishioon/aicat/internal/config"
	layout "github.com/fishioon/aicat/internal/home"
)

func TestProviderCredentialsBoundToEndpoint(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"one"},{"id":"two"}]}`)
	}))
	defer server.Close()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	input := Input{Name: "test", BaseURL: server.URL + "/a", Key: "first-secret"}
	id, err := store.Save(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetEnabled(id, []string{"two"}); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	original := read(layout.Config(root))
	if strings.Contains(original, input.Key) || !strings.Contains(original, "disabled:") || strings.Contains(read(layout.Models(root)), input.Key) {
		t.Fatal("incorrect settings or leaked key")
	}
	next := Input{ID: id, Name: "replacement", BaseURL: server.URL + "/b"}
	before := calls.Load()
	if _, err = store.Save(t.Context(), next); err == nil || calls.Load() != before {
		t.Fatal("reused a key at a new address")
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers[0].BaseURL = next.BaseURL
	if err = config.SetProviders(root, cfg.Providers); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(root); err == nil {
		t.Fatal("accepted mismatched credential after manual edit")
	}
	next.Key = "replacement-secret"
	if err = os.WriteFile(layout.Config(root), []byte("["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Save(t.Context(), next); err == nil {
		t.Fatal("saved with invalid YAML")
	}
	if keys := read(layout.ProviderKeys(root)); strings.Contains(keys, next.Key) || !strings.Contains(keys, input.Key) {
		t.Fatal("failed save changed credentials")
	}
	if err = os.WriteFile(layout.Config(root), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Save(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(layout.ProviderKeys(root)), input.Key) {
		t.Fatal("old key retained")
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := store.resolve(id + "/one")
	if err != nil || e.Key != next.Key || e.BaseURL != next.BaseURL {
		t.Fatal("lost credential on restart", err)
	}
	if err = store.Delete(id); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(layout.ProviderKeys(root)), next.Key) {
		t.Fatal("deleted key retained")
	}
	if err = layout.Check(root); err != nil {
		t.Fatal(err)
	}
}
