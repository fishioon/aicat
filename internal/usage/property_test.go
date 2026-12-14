package usage

import (
	"io"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSummaryConservationAndPeriodBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 3, 15, 30, 0, 0, loc)
	s := &Store{}
	models := []string{"gpt-4o", "claude-sonnet", "deepseek-chat", ""}
	providers := []string{"openai", "anthropic", "deepseek"}
	agents := []string{"Claude Code", "Codex", ""}

	for range 300 {
		dayOffset := rng.Intn(40) - 35
		hour := rng.Intn(24)
		minute := rng.Intn(60)
		at := time.Date(now.Year(), now.Month(), now.Day()+dayOffset, hour, minute, 0, 0, loc)
		status := 200
		if rng.Intn(5) == 0 {
			status = 500
		}
		s.records = append(s.records, Record{
			At:         at,
			Agent:      agents[rng.Intn(len(agents))],
			Provider:   providers[rng.Intn(len(providers))],
			Model:      models[rng.Intn(len(models))],
			Served:     "fallback-model",
			API:        "chat",
			Status:     status,
			Input:      int64(rng.Intn(1000)),
			Output:     int64(rng.Intn(500)),
			CacheRead:  int64(rng.Intn(400)),
			CacheWrite: int64(rng.Intn(200)),
			Ms:         int64(rng.Intn(3000) + 1),
			TTFTMs:     int64(rng.Intn(500)),
		})
	}

	for _, period := range Periods {
		rep, err := s.Summary(period, now)
		if err != nil {
			t.Fatalf("Summary(%s): %v", period, err)
		}
		var bucketReqs int
		var bucketToks int64
		for _, b := range rep.Buckets {
			bucketReqs += b.Requests
			for _, tok := range b.Tokens {
				bucketToks += tok
			}
		}
		if bucketReqs != rep.Total.Requests {
			t.Errorf("%s: bucket requests %d != total %d", period, bucketReqs, rep.Total.Requests)
		}
		if bucketToks != rep.Total.tokens() {
			t.Errorf("%s: bucket tokens %d != total %d", period, bucketToks, rep.Total.tokens())
		}
		for name, groups := range map[string][]Group{
			"models":    rep.Models,
			"providers": rep.Providers,
			"agents":    rep.Agents,
		} {
			var gReqs, gFails int
			var gToks int64
			for _, g := range groups {
				gReqs += g.Requests
				gFails += g.Failures
				gToks += g.tokens()
			}
			if gReqs != rep.Total.Requests || gFails != rep.Total.Failures || gToks != rep.Total.tokens() {
				t.Errorf("%s/%s: conservation violated (%d,%d,%d) vs (%d,%d,%d)",
					period, name, gReqs, gFails, gToks, rep.Total.Requests, rep.Total.Failures, rep.Total.tokens())
			}
		}
	}

	// Requests are appended in completion order, including those that cross midnight.
	todayOnly := &Store{records: []Record{
		{At: now.AddDate(0, 0, -2), Input: 999},
		{At: time.Date(2026, 12, 3, 10, 0, 0, 0, loc), Provider: "p", Model: "m", Status: 200, Input: 10},
		{At: now.AddDate(0, 0, -1), Input: 999},
		{At: time.Date(2026, 12, 4, 10, 0, 0, 0, loc), Provider: "p", Model: "m", Status: 200, Input: 999},
	}}
	rep, err := todayOnly.Summary("today", now)
	if err != nil {
		t.Fatalf("Summary(today): %v", err)
	}
	if rep.Total.Requests != 1 || rep.Total.Input != 10 {
		t.Errorf("Summary(today) expected one request and 10 input tokens: requests=%d input=%d", rep.Total.Requests, rep.Total.Input)
	}
}

func TestMeterSSEChunkBoundaryInvariance(t *testing.T) {
	streams := []struct {
		api  string
		body string
	}{
		{
			api: "anthropic",
			body: strings.Join([]string{
				`event: message_start`,
				`data: {"type":"message_start","message":{"model":"claude-3-7-sonnet","usage":{"input_tokens":120,"cache_read_input_tokens":80,"cache_creation_input_tokens":40}}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","delta":{"text":"hi"}}`,
				``,
				`event: message_delta`,
				`data: {"type":"message_delta","usage":{"output_tokens":55}}`,
				``,
			}, "\n"),
		},
		{
			api: "chat",
			body: strings.Join([]string{
				`data: {"model":"gpt-4o","choices":[{"delta":{"content":"hello"}}]}`,
				``,
				`data: {"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":200,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":50}}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"),
		},
		{
			api: "responses",
			body: strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"hi"}`,
				``,
				`data: {"type":"response.completed","response":{"model":"gpt-5","usage":{"input_tokens":300,"output_tokens":70,"input_tokens_details":{"cached_tokens":120}}}}`,
				``,
			}, "\n"),
		},
	}

	run := func(api, body string, splits []int) Record {
		s := &Store{}
		m := s.Begin(Record{Provider: "p", Model: "m", API: api}, time.Now())
		res := &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}
		_ = m.Response(res)
		raw := []byte(body)
		pos := 0
		for _, sz := range splits {
			if pos >= len(raw) {
				break
			}
			end := min(len(raw), pos+sz)
			m.write(raw[pos:end])
			pos = end
		}
		if pos < len(raw) {
			m.write(raw[pos:])
		}
		m.finish()
		return s.records[0]
	}

	rng := rand.New(rand.NewSource(99))
	for _, tc := range streams {
		want := run(tc.api, tc.body, []int{len(tc.body)})
		for range 50 {
			var splits []int
			for rem := len(tc.body); rem > 0; {
				sz := rng.Intn(17) + 1
				splits = append(splits, sz)
				rem -= sz
			}
			got := run(tc.api, tc.body, splits)
			if got.Input != want.Input || got.Output != want.Output || got.CacheRead != want.CacheRead || got.CacheWrite != want.CacheWrite || got.Served != want.Served {
				t.Fatalf("%s chunk invariance failed: got=%+v want=%+v", tc.api, got, want)
			}
		}
	}
}

func TestMeterCacheFullHitDoesNotDoubleCount(t *testing.T) {
	s := &Store{}
	m := s.Begin(Record{Provider: "p", Model: "m", API: "responses"}, time.Now())
	_ = m.Response(&http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("")),
	})
	m.write([]byte("data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":100}}}\n"))
	m.write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":100,\"output_tokens\":20,\"input_tokens_details\":{\"cached_tokens\":100}}}}\n"))
	m.finish()
	got := s.records[0]
	if got.Input != 0 || got.CacheRead != 100 || got.Output != 20 {
		t.Errorf("full cache hit double-counted: input=%d cacheRead=%d output=%d", got.Input, got.CacheRead, got.Output)
	}
}

func TestMeterOversizedSSELineDoesNotSplitIntoFakeEvent(t *testing.T) {
	s := &Store{}
	m := s.Begin(Record{Provider: "p", Model: "m", API: "chat"}, time.Now())
	_ = m.Response(&http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("")),
	})
	padding := strings.Repeat("x", maxEvent+10)
	tail := `data: {"model":"spoofed","usage":{"prompt_tokens":999,"completion_tokens":888}}`
	m.write([]byte("data: " + padding))
	m.write([]byte(tail + "\n"))
	m.finish()
	got := s.records[0]
	if got.Served != "" || got.Input != 0 || got.Output != 0 {
		t.Errorf("oversized SSE line tail leaked as event: got=%+v", got)
	}
}
