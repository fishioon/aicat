package traffic

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"testing"
)

func TestServiceStateMachineAndBoundsProperties(t *testing.T) {
	opts := Options{
		MaxRecords:        15,
		MaxBodyBytes:      128,
		MaxTotalBodyBytes: 512,
		SubscriberBuffer:  32,
	}
	svc, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()
	rec := svc.Recorder()

	rng := rand.New(rand.NewSource(1234))
	var lastID ID
	var ids []ID
	bodies := map[ID]BodyID{}
	hosts := []string{"api.example.com", "sub.example.com", "[::1]", "127.0.0.1:8080"}
	methods := []string{"GET", "POST", "PUT", "CONNECT"}

	checkInvariants := func() {
		t.Helper()
		svc.mu.Lock()
		defer svc.mu.Unlock()
		if len(svc.order) != len(svc.records) {
			t.Fatalf("order len %d != records len %d", len(svc.order), len(svc.records))
		}
		if len(svc.records) > opts.MaxRecords {
			t.Fatalf("records %d > MaxRecords %d", len(svc.records), opts.MaxRecords)
		}
		var actualBytes int64
		for _, b := range svc.bodies {
			if svc.records[b.owner] == nil {
				t.Fatalf("orphan body owned by evicted record %d", b.owner)
			}
			if int64(len(b.data)) > opts.MaxBodyBytes {
				t.Fatalf("body %s len %d > MaxBodyBytes %d", b.info.ID, len(b.data), opts.MaxBodyBytes)
			}
			if b.info.Captured != int64(len(b.data)) || b.info.Captured > b.info.Observed {
				t.Fatalf("body %s captured/observed mismatch: %+v len=%d", b.info.ID, b.info, len(b.data))
			}
			actualBytes += int64(len(b.data))
		}
		if actualBytes != svc.bodyBytes {
			t.Fatalf("tracked bodyBytes %d != actual %d", svc.bodyBytes, actualBytes)
		}
		if svc.bodyBytes > opts.MaxTotalBodyBytes {
			t.Fatalf("bodyBytes %d > MaxTotalBodyBytes %d", svc.bodyBytes, opts.MaxTotalBodyBytes)
		}
		for i := 1; i < len(svc.order); i++ {
			if svc.order[i] <= svc.order[i-1] {
				t.Fatalf("order not strictly ascending: %v", svc.order)
			}
		}
	}

	for step := range 400 {
		switch rng.Intn(6) {
		case 0, 1:
			host := hosts[rng.Intn(len(hosts))]
			method := methods[rng.Intn(len(methods))]
			id, err := rec.Begin(Start{
				Request: Request{
					Method: method,
					URL:    fmt.Sprintf("https://%s/step/%d", host, step),
					Header: http.Header{"X-Step": []string{strconv.Itoa(step)}},
				},
			})
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			if id <= lastID {
				t.Fatalf("ID not strictly increasing: %d <= %d", id, lastID)
			}
			lastID = id
			ids = append(ids, id)
			if info, err := rec.NewBody(id); err == nil {
				bodies[id] = info.ID
			}
		case 2:
			if len(ids) == 0 {
				continue
			}
			id := ids[rng.Intn(len(ids))]
			bid, ok := bodies[id]
			if !ok {
				continue
			}
			chunk := bytes.Repeat([]byte{'a' + byte(step%26)}, rng.Intn(80)+1)
			_, _ = rec.AppendBody(bid, chunk, rng.Intn(3) == 0, nil)
		case 3:
			if len(ids) == 0 {
				continue
			}
			id := ids[rng.Intn(len(ids))]
			_ = rec.Update(id, Observation{
				Point: ResponseReceived,
				Response: &Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"application/json; charset=utf-8"}},
				},
			})
		case 4:
			if len(ids) == 0 {
				continue
			}
			id := ids[rng.Intn(len(ids))]
			before, err := svc.Get(context.Background(), id)
			_ = rec.Finish(id, Completion{State: Completed})
			if err == nil && terminal(before.State) {
				if err := rec.Update(id, Observation{
					Point:    ResponseSent,
					Response: &Response{StatusCode: 500},
				}); err == nil {
					t.Fatalf("Update succeeded on terminal record %d", id)
				}
			}
		case 5:
			if rng.Intn(10) == 0 {
				if err := svc.Clear(); err != nil {
					t.Fatalf("Clear: %v", err)
				}
			}
		}
		checkInvariants()
	}

	var paged []ID
	var before ID
	for {
		page, err := svc.List(context.Background(), Query{Limit: 4, Before: before})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, item := range page.Items {
			paged = append(paged, item.ID)
		}
		if page.NextPage == "" {
			break
		}
		v, err := strconv.ParseUint(page.NextPage, 10, 64)
		if err != nil {
			t.Fatalf("NextPage %q: %v", page.NextPage, err)
		}
		before = ID(v)
	}
	full, err := svc.List(context.Background(), Query{Limit: 2000})
	if err != nil {
		t.Fatalf("List full: %v", err)
	}
	if len(paged) != len(full.Items) {
		t.Fatalf("paginated len %d != full len %d", len(paged), len(full.Items))
	}
	for i := range paged {
		if paged[i] != full.Items[i].ID {
			t.Fatalf("page mismatch at %d: %d != %d", i, paged[i], full.Items[i].ID)
		}
	}
}

func TestListHostFilterIPv6Equivalence(t *testing.T) {
	svc, err := New(Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()
	_, err = svc.Recorder().Begin(Start{
		Request: Request{Method: "GET", URL: "https://[::1]:8443/ping"},
	})
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	for _, host := range []string{"::1", "[::1]", "[::1]:8443"} {
		page, err := svc.List(context.Background(), Query{Host: host})
		if err != nil || len(page.Items) != 1 {
			t.Errorf("List(Host=%q) got %d items, err=%v", host, len(page.Items), err)
		}
	}
}

func TestOpenBodySnapshotIsolation(t *testing.T) {
	svc, err := New(Options{MaxRecords: 4, MaxBodyBytes: 1024, MaxTotalBodyBytes: 4096})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()
	rec := svc.Recorder()
	id, err := rec.Begin(Start{Request: Request{Method: "POST", URL: "https://example.com"}})
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	info, err := rec.NewBody(id)
	if err != nil {
		t.Fatalf("NewBody: %v", err)
	}
	if _, err := rec.AppendBody(info.ID, []byte("hello"), false, nil); err != nil {
		t.Fatalf("AppendBody: %v", err)
	}
	snap, err := svc.OpenBody(context.Background(), info.ID)
	if err != nil {
		t.Fatalf("OpenBody: %v", err)
	}
	if _, err := rec.AppendBody(info.ID, []byte(" world"), true, nil); err != nil {
		t.Fatalf("AppendBody 2: %v", err)
	}
	got, err := io.ReadAll(snap.Reader)
	snap.Reader.Close()
	if err != nil || string(got) != "hello" {
		t.Fatalf("snapshot mutated by later append: got=%q err=%v", got, err)
	}
}

func BenchmarkAppendBodyStreaming(b *testing.B) {
	chunk := bytes.Repeat([]byte("data: {\"delta\":\"x\"}\n"), 5)
	b.ReportAllocs()
	for range b.N {
		svc, _ := New(Options{MaxRecords: 10, MaxBodyBytes: 256 << 10, MaxTotalBodyBytes: 64 << 20})
		rec := svc.Recorder()
		id, _ := rec.Begin(Start{Request: Request{Method: "POST", URL: "https://api.example.com/v1/responses"}})
		info, _ := rec.NewBody(id)
		for range 2500 {
			_, _ = rec.AppendBody(info.ID, chunk, false, nil)
		}
		_, _ = rec.AppendBody(info.ID, nil, true, nil)
		svc.Close()
	}
}
