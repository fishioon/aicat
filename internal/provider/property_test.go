package provider

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestNewIDLockedProperties(t *testing.T) {
	s := &Store{models: map[string]ModelState{}}
	inputs := []struct {
		name string
		url  string
	}{
		{"OpenAI", "https://api.openai.com/v1"},
		{"OpenAI", "https://api.openai.com/v1"},
		{"中文供应商", "https://api.deepseek.com/v1"},
		{"纯中文", "https://www.api.moonshot.cn/v1"},
		{"纯中文", "https://127.0.0.1:8080/v1"},
		{"---///---", "https://[::1]:8080/v1"},
		{"A/B/C", "https://example.com/v1"},
	}
	seen := map[string]bool{}
	for _, in := range inputs {
		id := s.newIDLocked(in.name, in.url)
		if id == "" || strings.Contains(id, "/") {
			t.Fatalf("invalid generated id %q for %+v", id, in)
		}
		for _, r := range id {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				t.Fatalf("id %q contains illegal rune %q", id, r)
			}
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
		s.entries = append(s.entries, entry{Provider: config.Provider{ID: id, Name: in.name, BaseURL: in.url}})
	}
}

func TestResolveAndCatalogProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(2026))
	modelPool := []string{"gpt-4o", "claude-sonnet", "deepseek-r1", "openai/gpt-4o", "qwen-max"}
	for range 200 {
		s := &Store{models: map[string]ModelState{}}
		nProviders := rng.Intn(4) + 1
		for i := range nProviders {
			id := s.newIDLocked("prov", "https://example.com/v1")
			var ms []Model
			var picked []string
			for _, mid := range modelPool {
				if rng.Intn(2) == 0 {
					ms = append(ms, Model{ID: mid, Name: mid})
					if rng.Intn(2) == 0 {
						picked = append(picked, mid)
					}
				}
			}
			var disabled []string
			if i%2 == 0 {
				disabled = picked
			}
			s.entries = append(s.entries, entry{Provider: config.Provider{ID: id, Name: id, BaseURL: "https://example.com/v1", Disabled: disabled}})
			s.models[id] = ModelState{ModelList: ModelList{Models: ms}}
		}

		for _, item := range s.catalog() {
			e, name, err := s.resolve(item.ID)
			if err != nil {
				t.Fatalf("catalog item %q failed resolve: %v", item.ID, err)
			}
			if e.ID != item.Provider || item.Provider+"/"+name != item.ID {
				t.Fatalf("catalog item %q resolved to (%q, %q)", item.ID, e.ID, name)
			}
		}

		for _, mid := range modelPool {
			if strings.Contains(mid, "/") {
				continue
			}
			var providersOffering []string
			for _, e := range s.entries {
				if !e.offers(mid) {
					continue
				}
				for _, m := range s.models[e.ID].Models {
					if m.ID == mid {
						providersOffering = append(providersOffering, e.ID)
						break
					}
				}
			}
			e, name, err := s.resolve(mid)
			switch len(providersOffering) {
			case 1:
				if err != nil || e.ID != providersOffering[0] || name != mid {
					t.Fatalf("unique bare model %q: got (%q,%q,%v) want %q", mid, e.ID, name, err, providersOffering[0])
				}
			default:
				if err == nil {
					t.Fatalf("ambiguous/missing bare model %q (providers=%v) unexpectedly resolved to %q", mid, providersOffering, e.ID)
				}
			}
		}
	}
}

func TestValidateBaseURLProperties(t *testing.T) {
	valid := []string{
		"https://api.openai.com/v1",
		"http://localhost:8080/v1",
		"http://127.0.0.1:11434/v1",
		"http://[::1]:8080/v1",
	}
	for _, u := range valid {
		if err := validateBaseURL(u); err != nil {
			t.Errorf("validateBaseURL(%q) = %v, want nil", u, err)
		}
	}
	invalid := []string{
		"http://api.openai.com/v1",
		"http://192.168.1.10:8080/v1",
		"https://user:pass@api.openai.com/v1",
		"https://api.openai.com/v1?key=1",
		"https://api.openai.com/v1#frag",
		"ftp://api.openai.com/v1",
		"",
	}
	for _, u := range invalid {
		if err := validateBaseURL(u); err == nil {
			t.Errorf("validateBaseURL(%q) = nil, want error", u)
		}
	}
}

func TestAskUsageIdempotence(t *testing.T) {
	cases := []struct {
		in      string
		changed bool
	}{
		{`{"model":"a","stream":true}`, true},
		{`{"model":"a","stream":false}`, false},
		{`{"model":"a","stream":true,"stream_options":{"include_usage":false}}`, false},
		{`{"model":"a","stream":true,"stream_options":{"include_usage":true}}`, false},
		{`{"model":"a","stream":true,"stream_options":{}}`, true},
		{`{"model":"a","stream":true,"stream_options":null}`, true},
	}
	for _, tc := range cases {
		var q map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.in), &q); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got := askUsage(q); got != tc.changed {
			t.Errorf("askUsage(%s) = %v, want %v", tc.in, got, tc.changed)
		}
		if askUsage(q) {
			t.Errorf("second askUsage(%s) not idempotent", tc.in)
		}
	}
}
