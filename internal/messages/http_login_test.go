package messages

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type loginRequests chan time.Time

func (requests loginRequests) RoundTrip(*http.Request) (*http.Response, error) {
	requests <- time.Now()
	return &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Body:       io.NopCloser(strings.NewReader(`{"error":"请先登录","url":"/login"}`)),
	}, nil
}

func TestHTTPLoginBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ch := &Channel{changed: func() {}}
		client, err := newHTTPSourceClient("http://localhost", "")
		if err != nil {
			t.Fatal(err)
		}
		requests := make(loginRequests, 1)
		client.client.Transport = requests
		done := make(chan error, 1)
		go func() {
			_, err := ch.awaitHTTPConnect(ctx, client, httpConnectRequest{}, func() error { return nil })
			done <- err
		}()

		checkRequest := func(after time.Duration) {
			t.Helper()
			start := time.Now()
			got := (<-requests).Sub(start)
			synctest.Wait()
			if got != after {
				t.Fatalf("next request after %v, want %v", got, after)
			}
		}
		checkRequest(0)
		if ch.state.Progress == nil || ch.state.Progress.URL != "http://localhost/login" {
			t.Fatal("missing initial login prompt")
		}
		for _, stage := range []struct {
			count    int
			interval time.Duration
		}{
			{30, 2 * time.Second},
			{12, 5 * time.Second},
			{6, 10 * time.Second},
			{4, 30 * time.Second},
			{3, time.Minute},
		} {
			for range stage.count {
				checkRequest(stage.interval)
			}
		}

		time.Sleep(15 * time.Second)
		ch.ResumeHTTPLogin()
		checkRequest(0)
		for range 30 {
			checkRequest(2 * time.Second)
		}
		checkRequest(5 * time.Second)
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatalf("cancel login: %v", err)
		}
		ch.ResumeHTTPLogin()
	})
}
