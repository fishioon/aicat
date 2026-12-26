package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/provider"
)

func TestRoomModelCatalog(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "cache", "codex-models.json")
	open := func() *provider.Store {
		t.Helper()
		store, err := provider.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cacheRoomModels(store, path, "Room role", ""))
		return store
	}
	check := func(want ...string) []entry {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("fixture-secret")) || bytes.Contains(data, []byte("http://")) {
			t.Fatal("catalog exposed provider configuration")
		}
		var doc struct{ Models []entry }
		if err := json.Unmarshal(data, &doc); err != nil || doc.Models == nil {
			t.Fatalf("invalid catalog: %s", data)
		}
		var got []string
		for _, m := range doc.Models {
			if m.Messages.Instructions != "Room role" {
				t.Fatal("custom Room role missing after catalog refresh")
			}
			got = append(got, m.Slug)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("catalog = %v, want %v", got, want)
		}
		return doc.Models
	}
	var synced atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if synced.Load() {
			fmt.Fprint(w, `{"data":[{"id":"deepseek-flash"},{"id":"new"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"deepseek-flash"},{"id":"other","modalities":{"input":["text"]}}]}`)
	}))
	defer upstream.Close()

	store := open()
	check()
	id, err := store.Save(t.Context(), provider.Input{Name: "Netcat", BaseURL: upstream.URL + "/v1", Key: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	const flash = "netcat/deepseek-flash"
	filtered := filepath.Join(home, "cache", "limited.json")
	stop := cacheRoomModels(store, filtered, "Room role", "other")
	defer stop()
	if data, err := os.ReadFile(filtered); err != nil || bytes.Contains(data, []byte(flash)) {
		t.Fatalf("unselected provider in scoped catalog: %s %v", data, err)
	}
	models := check(flash, "netcat/other")
	if !slices.Contains(models[0].Modalities, "image") || slices.Contains(models[1].Modalities, "image") {
		t.Fatal("missing modalities and explicit text-only models must remain distinct")
	}
	synced.Store(true)
	if err := store.Sync(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	check(flash, "netcat/new")
	if err := store.SetEnabled(id, []string{"deepseek-flash"}); err != nil {
		t.Fatal(err)
	}
	check(flash)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	store = open()
	check(flash)
	if err := store.Delete(id); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestDriverStopsRefreshingCatalogOnClose(t *testing.T) {
	home := t.TempDir()
	providers, err := provider.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	def := Definition()
	path := catalogPath(home)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("catalog created before driver start")
	}
	driver := def.New(agent.Runtime{Home: home, Providers: providers})
	driver.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"test"}]}`)
	}))
	defer upstream.Close()
	if _, err := providers.Save(t.Context(), provider.Input{Name: "local", BaseURL: upstream.URL + "/v1", Key: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("closed driver is still updating its catalog")
	}
}
