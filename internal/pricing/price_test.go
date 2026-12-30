package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	layout "github.com/fishioon/aicat/internal/home"
	"go.yaml.in/yaml/v4"
)

func TestOfflinePrices(t *testing.T) {
	for _, model := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra", "vendor/gpt-6.3-astra(high)", "gpt-6.3-astra[1M]"} {
		p, ok := (Table{}).Lookup("chatgpt.com", model)
		if !ok || p.Input != 8 || p.Output != 40 || p.CacheRead != 0.4 || p.CacheWrite != 10 {
			t.Fatalf("%s: %+v", model, p)
		}
		if p.At(272000).Input != 8 || p.At(272001).Input != 16 {
			t.Fatal(p.Tiers)
		}
	}
	if p, ok := (Table{}).Lookup("relay", "anthropic/claude-opus-4.6"); !ok || p.CacheWrite1h != p.Input*2 {
		t.Fatal(p)
	}
	if _, ok := (Table{}).Lookup("relay", "mystery-1"); ok {
		t.Error("unknown price is not zero")
	}
}

func TestPricePriority(t *testing.T) {
	var policy Policy
	err := yaml.Load([]byte(`rate: 0.5
models:
  own:
    input: 2
    output: 8
    cache_read: 0.25
    cache_write: 2.5
    tiers: [{above: 100, output: 10}]
  free: {input: 0, output: 0}
`), &policy)
	if err != nil {
		t.Fatal(err)
	}
	table := Table{Policies: map[string]Policy{"relay": policy}, Sources: map[string]Source{"relay": {Listed: map[string]Price{"own": {Input: 1}, "gpt-6.3-astra": {Input: 3, Output: 9}}}}}
	if p, ok := table.Lookup("relay", "own"); !ok || p.Input != 2 || p.CacheRead != 0.25 || p.At(101).Output != 10 || p.At(101).CacheWrite != 2.5 {
		t.Fatal(p)
	}
	if p, ok := table.Lookup("relay", "free"); !ok || p.Cost(1, 2, 3, 4) != 0 {
		t.Fatal(p)
	}
	if p, ok := table.Lookup("relay", "gpt-6.3-astra"); !ok || p.Input != 1.5 || p.Output != 4.5 {
		t.Fatal(p)
	}
	if p, ok := table.Lookup("relay", "openai/gpt-6.3-astra"); !ok || p.At(300000).Input != 8 {
		t.Fatal(p)
	}
	if err := yaml.Load([]byte("models: {broken: {input: -1, output: 0}}"), &policy); err == nil {
		t.Error("bad override accepted")
	}
}

func TestListedPrice(t *testing.T) {
	flat := json.RawMessage(`{"prompt":"0.000003","completion":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375"}`)
	p := Listed(nil, flat)
	if p == nil || math.Abs(p.Cost(1000, 10, 100, 200)-0.00393) > 1e-12 {
		t.Fatal(p)
	}
	p = Listed(json.RawMessage(`{"input":0,"output":0}`), flat)
	if p == nil || p.Input != 0 {
		t.Fatal(p)
	}
	for _, bad := range []string{"null", "{}", `{"input":1}`, `{"input":-1,"output":1}`, `{"input":1e90,"output":1}`, `{"input":1,"output":1,"tiers":[{"above":10,"output":-1}]}`} {
		if Listed(json.RawMessage(bad), nil) != nil {
			t.Error(bad)
		}
	}
}

func TestCatalogRefresh(t *testing.T) {
	const payload = `{"anthropic":{"models":{"a":{"cost":{"input":0,"output":0}}}},"openai":{"models":{"gpt-x":{"canonical_model_id":"openai/gpt-x","cost":{"input":1,"output":3,"cache_read":0.25,"tiers":[{"tier":{"type":"context","size":100},"input":2}]}}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/invalid" {
			fmt.Fprint(w, `{"junk":{}}`)
			return
		}
		fmt.Fprint(w, payload)
	}))
	defer srv.Close()
	home := t.TempDir()
	path := layout.Prices(home)
	if _, err := fetch(t.Context(), srv.URL, path); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(t.Context(), srv.URL+"/invalid", path); err == nil {
		t.Fatal("replaced valid cache")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != payload {
		t.Fatal(string(b), err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var cached *Catalog
	Run(ctx, home, func(c *Catalog) { cached = c; cancel() })
	if cached == nil {
		t.Fatal("cache was not loaded")
	}
	p, ok := (Table{Catalog: cached}).Lookup("relay", "gpt-x")
	if !ok || p.At(101).Input != 2 || p.At(101).CacheRead != 0.25 {
		t.Fatal(p)
	}
}

func TestPeakTimeUsesRecordTimestamp(t *testing.T) {
	p, ok := (Table{}).Lookup("api.deepseek.com", "deepseek-v4-pro")
	if !ok || p.Input == 0 {
		t.Fatal(p)
	}
	peak := time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC)
	if p.In(peak).Input != 2*p.Input || p.In(peak.Add(3*time.Hour)).Input != p.Input {
		t.Fatal(p)
	}
}
