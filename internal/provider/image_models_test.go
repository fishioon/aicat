package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestImageModelSelection(t *testing.T) {
	const sunburst = "gpt-image-2.6-sunburst"
	const flare = "gpt-image-2.6-flare"
	const legacy = "gpt-image-2"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			t.Errorf("unexpected generation request to %s", r.URL.Path)
		}
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"vision","modalities":{"input":["image","text"]}},
			{"id":"gpt-image-2"},{"id":"text-embedding-3-large"},
			{"id":"gpt-image-2.6-flare"},{"id":"gpt-image-2.6-sunburst"}]}`)
	}))
	defer upstream.Close()
	home := t.TempDir()
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.Save(t.Context(), Input{Name: "test", BaseURL: upstream.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.ImageModels(id); len(got) != 3 || got[0] != sunburst {
		t.Fatalf("default image models = %v", got)
	}
	if err := store.SetEnabled(id, []string{"vision", legacy, flare}); err != nil {
		t.Fatal(err)
	}
	if err := store.Sync(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	store, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	views, _ := store.Snapshot()
	var kinds []string
	for _, m := range views[0].Models.Models {
		kinds = append(kinds, m.Kind)
	}
	if !slices.Equal(kinds, []string{"chat", "image", "other", "image", "image"}) {
		t.Fatalf("provider catalog after reload = %v", kinds)
	}
	if got := store.ChatModels("responses"); len(got) != 1 || got[0].ID != "vision" {
		t.Fatalf("conversation models = %v", got)
	}
	if got := store.ImageModels(id); !slices.Equal(got, []string{flare, legacy}) {
		t.Fatalf("image models after reload = %v", got)
	}
	if _, _, err := store.GenerateImage(t.Context(), id, sunburst, "test"); err == nil {
		t.Fatal("disabled model accepted")
	}
	if err := store.SetEnabled(id, []string{"vision"}); err != nil {
		t.Fatal(err)
	}
	if got := store.ImageModels(id); len(got) != 0 {
		t.Fatalf("image models after disabling all = %v", got)
	}
	if _, _, err := store.GenerateImage(t.Context(), id, "", "test"); err == nil {
		t.Fatal("generation succeeded without an enabled image model")
	}
}
