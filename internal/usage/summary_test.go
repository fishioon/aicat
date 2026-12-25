package usage

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func BenchmarkDashboard(b *testing.B) {
	now := time.Now()
	for _, period := range Periods {
		for _, mode := range []string{"cold", "idle", "active"} {
			b.Run(period+"/"+mode, func(b *testing.B) {
				s := &Store{}
				r := Record{At: now, Status: 200, Provider: "local", Model: "chat", Agent: "Codex", Input: 100, Output: 20, Ms: 310, TTFTMs: 70}
				for i := range 100000 {
					item := r
					item.At = now.AddDate(0, 0, -(i % 30))
					s.records = append(s.records, item)
				}
				if _, err := s.Summary(period, now); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				for b.Loop() {
					if mode == "cold" {
						s.windows = nil
					}
					if mode == "active" {
						s.Append(r)
					}
					if _, err := s.Summary(period, now); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func TestSummaryIncremental(t *testing.T) {
	now := time.Now()
	s := &Store{}
	check := func(at time.Time) {
		t.Helper()
		for _, period := range Periods {
			got, err := s.Summary(period, at)
			if err != nil {
				t.Fatal(err)
			}
			fresh := &Store{records: s.records}
			want, err := fresh.Summary(period, at)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s at %s: incremental report differs from full scan: got %+v, want %+v", period, at, got, want)
			}
			got.Name(func(string) string { return "renamed" })
			got.Buckets[0].Tokens["modified"] = 1
			if len(got.Models) > 0 {
				got.Models[0].Name = "modified"
			}
		}
	}
	check(now)
	for i, offset := range []int{0, -1, 0, -28, -4, 1} {
		s.Append(Record{At: now.AddDate(0, 0, offset), Provider: "provider", Model: "model", Input: 42, Output: 13, Status: 200 + i*50, Ms: 320, TTFTMs: 30})
		check(now)
	}
	check(now)
	check(now.AddDate(0, 0, 1))
	check(now.In(time.FixedZone("west", -7*3600)))
	check(now)
}

func TestSummaryHistoryOutsidePeriod(t *testing.T) {
	now := time.Now()
	s := &Store{}
	report, err := s.Summary("today", now)
	if err != nil || report.HasHistory {
		t.Fatal(report, err)
	}
	s.Append(Record{At: now.AddDate(0, 0, -1), Status: 200})
	report, err = s.Summary("today", now)
	if err != nil || !report.HasHistory || report.Total.Requests != 0 {
		t.Fatal(report, err)
	}
}

func TestSummaryPrunedPrefix(t *testing.T) {
	now := time.Now()
	s := &Store{records: []Record{{At: now.AddDate(0, 0, -40)}, {At: now, Input: 3}}}
	if _, err := s.Summary("today", now); err != nil {
		t.Fatal(err)
	}
	s.Append(Record{At: now, Input: 7})
	report, err := s.Summary("today", now)
	if err != nil || report.Total.Input != 10 || len(s.records) != 2 {
		t.Fatal(report.Total, err)
	}
}

func TestSummaryWhileAppending(t *testing.T) {
	s := &Store{}
	now := time.Now()
	var wg sync.WaitGroup
	for _, period := range Periods {
		wg.Go(func() {
			for range 100 {
				s.Append(Record{At: now, Input: 1})
				report, err := s.Summary(period, now)
				if err != nil || report.Total.Input != int64(report.Total.Requests) {
					t.Error(report.Total, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestHistoricalSummaryDropsExpiredRecords(t *testing.T) {
	now := time.Now()
	past := now.AddDate(0, 0, -40)
	s := &Store{records: []Record{{At: past, Input: 7}}}
	before, _ := s.Summary("today", past)
	s.Append(Record{At: now})
	after, _ := s.Summary("today", past)
	if before.Total.Input != 7 || after.Total.Input != 0 {
		t.Fatal(before.Total, after.Total)
	}
}
