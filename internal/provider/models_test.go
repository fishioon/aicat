package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayModelMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[
			{"id":"deepseek-flash","name":"DeepSeek V4.1 Flash 1214","context_length":1048576,
			 "architecture":{"input_modalities":["text","image"]}},
			{"id":"text-only","architecture":{"input_modalities":["text"]}},
			{"id":"unknown"},
			{"id":"explicit","modalities":{"input":["text"]},"architecture":{"input_modalities":["image"]}}
		]}`)
	}))
	defer server.Close()
	models, _, err := fetchModels(t.Context(), server.Client(), server.URL, "")
	if err != nil || len(models) != 4 {
		t.Fatalf("model list: %v, %v", models, err)
	}
	if m := models[0]; m.Name != "DeepSeek V4.1 Flash 1214" || m.Context != 1048576 || m.Images == nil || !*m.Images {
		t.Fatalf("gateway fields missing: %+v", m)
	}
	if models[2].Images != nil {
		t.Fatal("missing modalities should stay unknown")
	}
	for _, i := range []int{1, 3} {
		if images := models[i].Images; images == nil || *images {
			t.Errorf("model %d should be text only", i)
		}
	}
}

func TestModelListPricesPersist(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Magpie-Prices") != "1" {
			t.Error("missing price request")
		}
		fmt.Fprint(w, `{"data":[{"id":"a","magpie_price":{"input":2,"output":3,"tiers":[{"above":100,"input":4}]}},{"id":"b","pricing":{"prompt":"0.000005","completion":"0.000007"}},{"id":"c","pricing":"invalid"}]}`)
	}))
	defer server.Close()
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Save(t.Context(), Input{Name: "local", BaseURL: server.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := s.PriceSources()
	prices := sources[id].Listed
	if len(prices) != 2 || prices["a"].At(101).Input != 4 || prices["b"].Output != 7 {
		t.Fatal(prices)
	}
}
