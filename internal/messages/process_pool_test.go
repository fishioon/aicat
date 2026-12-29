package messages

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/config"
)

type standbyRequests struct {
	calls atomic.Int32
}

func (r *standbyRequests) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Body.Close()
	r.calls.Add(1)
	return &http.Response{StatusCode: http.StatusConflict, Body: io.NopCloser(strings.NewReader(`{"error":"ACCOUNT_INACTIVE","active_account_id":"A"}`))}, nil
}

func TestSharedAccountStandby(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		proc := &channelhost.Process{}
		g := &accountGroup{process: proc, changed: make(chan struct{}), owner: &managedProcess{Process: proc}, target: "A"}
		requests := &standbyRequests{}
		for _, id := range []string{"B", "C", "D"} {
			ch := &Channel{managed: true, Account: config.Channel{AccountID: id}, changed: func() {}, proc: &managedProcess{Process: proc, group: g}}
			client, err := newHTTPSourceClient("http://localhost", "")
			if err != nil {
				t.Fatal(err)
			}
			client.client.Transport = requests
			go func() {
				_, _ = ch.awaitHTTPConnect(ctx, client, httpConnectRequest{AccountID: id}, func() error { return nil })
			}()
		}
		synctest.Wait()
		if n := requests.calls.Load(); n != 3 {
			t.Fatalf("initial requests = %d", n)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if n := requests.calls.Load(); n != 3 {
			t.Fatalf("standby accounts retried while A was active: %d requests", n)
		}
		g.mu.Lock()
		g.owner, g.target = nil, ""
		g.notify()
		g.mu.Unlock()
		synctest.Wait()
		if n := requests.calls.Load(); n != 4 {
			t.Fatalf("expected one shared check after disconnect, got %d", n-3)
		}
		time.Sleep(5*time.Second - time.Millisecond)
		synctest.Wait()
		if n := requests.calls.Load(); n != 4 {
			t.Fatal("checked account before the five-second interval")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if n := requests.calls.Load(); n != 5 {
			t.Fatalf("expected one retry for all three standby accounts, got %d", n-4)
		}
	})
}
