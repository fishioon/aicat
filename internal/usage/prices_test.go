package usage

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/pricing"
)

func TestCostByRequestAndGroup(t *testing.T) {
	now := time.Now()
	s := &Store{}
	for _, in := range []int64{100000, 100000, 272000} {
		s.Append(Record{At: now, Model: "gpt-6.3-astra", Provider: "chatgpt.com", Input: in, CacheRead: 1, Output: 2, Status: 200})
	}
	s.Append(Record{At: now, Model: "unknown", Output: 20, Status: 200})
	s.Append(Record{At: now, Model: "unknown", Status: 503})
	want := (2*(100000*8+0.4+2*40) + 272000*16 + 0.8 + 2*60) / 1e6
	for _, period := range Periods {
		r, err := s.Summary(period, now)
		if err != nil {
			t.Fatal(err)
		}
		if r.Total.Priced != 3 || r.Total.Unpriced != 1 || r.Total.Failures != 1 {
			t.Fatal(r.Total)
		}
		for _, g := range []Group{r.Total, r.Models[0], r.Providers[0], r.Agents[0]} {
			if math.Abs(g.Cost-want) > 1e-10 {
				t.Fatalf("got %+v, want %v", g, want)
			}
		}
	}
	s.SetSources(map[string]pricing.Policy{"chatgpt.com": {Rate: 0.5}}, nil, 2)
	s.SetSources(nil, nil, 1)
	r, _ := s.Summary("today", now)
	if math.Abs(r.Total.Cost-want/2) > 1e-10 {
		t.Fatalf("stale cost: %+v", r.Total)
	}
}

func TestClaudeCacheWriteSplit(t *testing.T) {
	var e event
	if err := json.Unmarshal([]byte(`{"usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_creation":{"ephemeral_1h_input_tokens":300,"ephemeral_5m_input_tokens":700}}}`), &e); err != nil {
		t.Fatal(err)
	}
	m := Meter{rec: Record{API: "anthropic", Model: "claude-opus-4-6", Provider: "anthropic", Status: 200, At: time.Now()}}
	m.read(e)
	s := Store{records: []Record{m.rec}}
	r, _ := s.Summary("today", m.rec.At)
	if r.Total.CacheWrite != 1000 || r.Total.Cost != (10*5+700*6.25+300*10)/1e6 {
		t.Fatal(r.Total)
	}
}
