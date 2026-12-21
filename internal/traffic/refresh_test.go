package traffic

import (
	"context"
	"testing"
)

func BenchmarkTrafficRefresh(b *testing.B) {
	s, _ := New(Options{})
	defer s.Close()
	var id ID
	for range 2000 {
		id, _ = s.Recorder().Begin(Start{Request: Request{Method: "GET", URL: "https://example.test/api"}})
	}
	obs := Observation{Point: ResponseReceived, Response: &Response{StatusCode: 200}}
	sub, err := s.Subscribe(2000)
	if err != nil {
		b.Fatal(err)
	}
	defer sub.Close()
	if _, _, err := sub.Read(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := s.Recorder().Update(id, obs); err != nil {
			b.Fatal(err)
		}
		items, _, err := sub.Read(b.Context())
		if err != nil || len(items) != 1 || items[0].ID != id {
			b.Fatal(err)
		}
	}
}

func TestSubscriptionMatchesList(t *testing.T) {
	s, _ := New(Options{MaxRecords: 20})
	defer s.Close()
	rec := s.Recorder()
	for range 30 {
		rec.Begin(Start{})
	}
	small, _ := s.Subscribe(7)
	large, _ := s.Subscribe(50)
	views := map[*Subscription]map[ID]Summary{small: {}, large: {}}
	check := func(sub *Subscription) {
		t.Helper()
		view := views[sub]
		items, removed, err := sub.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range removed {
			if _, ok := view[id]; !ok {
				t.Fatalf("unexpected removal %d", id)
			}
			delete(view, id)
		}
		for i, item := range items {
			if item.Revision <= view[item.ID].Revision || i > 0 && items[i-1].ID >= item.ID {
				t.Fatalf("duplicate, stale or out-of-order update %+v", item)
			}
			view[item.ID] = item
		}
		page, err := s.List(t.Context(), Query{Limit: sub.limit})
		if err != nil || len(page.Items) != len(view) {
			t.Fatal(len(page.Items), len(view), err)
		}
		for _, item := range page.Items {
			if item != view[item.ID] {
				t.Fatalf("record %d differs from List", item.ID)
			}
		}
		select {
		case <-sub.Changes:
			t.Fatal("stale wakeup")
		default:
		}
	}
	check(small)
	check(large)
	for i := range 1200 {
		if i%203 == 0 {
			s.Clear()
		}
		id, _ := rec.Begin(Start{})
		for j := range 4 {
			rec.Update(id-ID(j), Observation{Point: ResponseReceived, Response: &Response{StatusCode: 200}})
		}
		if i%3 == 0 {
			check(small)
		}
	}
	check(small)
	check(large)
	s.Clear()
	check(small)
	check(large)
}

func TestSubscriptionLifecycle(t *testing.T) {
	s, _ := New(Options{})
	sub, _ := s.Subscribe(20)
	id, _ := s.Recorder().Begin(Start{})
	<-sub.Changes
	sub.Read(t.Context())
	for range 1000 {
		s.Recorder().Update(id, Observation{Point: ResponseReceived, Response: &Response{StatusCode: 200}})
	}
	select {
	case <-sub.Changes:
	default:
		t.Fatal("missing wakeup")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := sub.Read(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	rows, _, err := sub.Read(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Revision != 1001 {
		t.Fatal(rows, err)
	}
	s.Close()
	if _, ok := <-sub.Changes; ok {
		t.Fatal("subscription still open")
	}
	if _, _, err := sub.Read(t.Context()); err != ErrClosed {
		t.Fatal(err)
	}
	sub.Close()
}
