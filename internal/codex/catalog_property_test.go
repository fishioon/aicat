package codex

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestParseDeterminismOnDuplicateBareIDs(t *testing.T) {
	raw := []byte(`{
		"openrouter": {
			"models": {
				"openai/gpt-4o": {"name": "GPT-4o OpenAI", "limit": {"input": 128000}, "modalities": {"input": ["text", "image"]}},
				"azure/gpt-4o": {"name": "GPT-4o Azure", "limit": {"input": 64000}, "modalities": {"input": ["text"]}},
				"custom/gpt-4o": {"name": "GPT-4o Custom", "limit": {"input": 32000}, "modalities": {"input": ["text"]}}
			}
		}
	}`)
	first, err := parseCatalog(raw)
	if err != nil {
		t.Fatalf("parseCatalog: %v", err)
	}
	want := first["gpt-4o"]
	for i := range 100 {
		got, err := parseCatalog(raw)
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if got["gpt-4o"].Name != want.Name || got["gpt-4o"].Context != want.Context || got["gpt-4o"].Images != want.Images {
			t.Fatalf("parseCatalog non-deterministic at run %d: got=%+v want=%+v", i, got["gpt-4o"], want)
		}
	}
}

func TestLookupVariantAndTagStripping(t *testing.T) {
	c := &Catalog{
		loaded: true,
		byID: map[string]CatalogInfo{
			"claude-3.7-sonnet": {Name: "Claude 3.7 Sonnet", Context: 200000, Efforts: []string{"low", "high"}, Images: true},
		},
	}
	cases := []string{
		"claude-3.7-sonnet",
		"anthropic/claude-3.7-sonnet",
		"anthropic/Claude-3.7-Sonnet:thinking",
		"claude-3.7-sonnet(thinking)",
		"claude-3.7-sonnet (thinking)",
		"openrouter/claude-3.7-sonnet (preview):free",
	}
	for _, id := range cases {
		info, ok := c.Lookup(id)
		if !ok || info.Name != "Claude 3.7 Sonnet" {
			t.Errorf("Lookup(%q) = (%+v, %v), want match", id, info, ok)
		}
		if ok {
			info.Efforts[0] = "mutated"
		}
	}
	info, _ := c.Lookup("claude-3.7-sonnet")
	if !slices.Equal(info.Efforts, []string{"low", "high"}) {
		t.Fatalf("Lookup leaked internal Efforts slice: %v", info.Efforts)
	}
}

func TestParseMajorityVoting(t *testing.T) {
	doc := map[string]any{
		"p1": map[string]any{"models": map[string]any{"m1": map[string]any{"name": "Alpha", "limit": map[string]int{"input": 100}, "modalities": map[string]any{"input": []string{"text", "image"}}}}},
		"p2": map[string]any{"models": map[string]any{"m1": map[string]any{"name": "Alpha", "limit": map[string]int{"input": 100}, "modalities": map[string]any{"input": []string{"text", "image"}}}}},
		"p3": map[string]any{"models": map[string]any{"m1": map[string]any{"name": "Beta", "limit": map[string]int{"input": 200}, "modalities": map[string]any{"input": []string{"text"}}}}},
	}
	b, _ := json.Marshal(doc)
	byID, err := parseCatalog(b)
	if err != nil {
		t.Fatalf("parseCatalog: %v", err)
	}
	info := byID["m1"]
	if info.Name != "Alpha" || info.Context != 100 || !info.Images {
		t.Fatalf("majority voting mismatch: %+v", info)
	}
}
