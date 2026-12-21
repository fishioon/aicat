//go:build !nogui

package app

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/fishioon/aicat/internal/traffic"
)

type TrafficBatch struct {
	Reset   bool              `json:"reset"`
	Items   []traffic.Summary `json:"items"`
	Removed []traffic.ID      `json:"removed"`
	SentAt  int64             `json:"sentAt"`
}

func (d *Desktop) WatchTraffic(ctx context.Context, updates *mygo.Channel[TrafficBatch]) error {
	return d.watchTraffic(ctx, updates.Send)
}

func (d *Desktop) watchTraffic(ctx context.Context, send func(TrafficBatch) error) error {
	trafficViews.Add(1)
	defer trafficViews.Add(-1)
	sub, err := d.app.r.traffic.Subscribe(2000)
	if err != nil {
		return err
	}
	defer sub.Close()

	publish := func(reset bool) error {
		items, removed, err := sub.Read(ctx)
		if err != nil {
			return err
		}
		if !reset && len(items) == 0 && len(removed) == 0 {
			return nil
		}
		return send(TrafficBatch{Reset: reset, Items: items, Removed: removed, SentAt: time.Now().UnixMilli()})
	}
	if err := publish(true); err != nil {
		return err
	}
	// Publish the first change immediately, then coalesce bursts at 10 Hz.
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, open := <-sub.Changes:
			if !open {
				return traffic.ErrClosed
			}
		}
		if delay := time.Until(next); delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		next = time.Now().Add(100 * time.Millisecond)
		if err := publish(false); err != nil {
			return err
		}
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func curlRequest(r traffic.Request, reader io.Reader) (string, error) {
	b, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		return "", errors.New("请求正文不可用")
	}
	parts := []string{"curl --request " + shellQuote(r.Method), "--url " + shellQuote(r.URL), "--compressed"}
	skip := map[string]bool{"content-length": true, "transfer-encoding": true, "connection": true, "proxy-connection": true, "keep-alive": true, "te": true, "trailer": true, "upgrade": true, "accept-encoding": true}
	for _, value := range r.Header.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			skip[strings.ToLower(strings.TrimSpace(key))] = true
		}
	}
	keys := make([]string, 0, len(r.Header))
	for k := range r.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !skip[strings.ToLower(k)] {
			for _, v := range r.Header[k] {
				parts = append(parts, "--header "+shellQuote(k+": "+v))
			}
		}
	}
	if len(b) > 0 {
		parts = append(parts, "--data-raw "+shellQuote(string(b)))
	}
	return strings.Join(parts, " \\\n  "), nil
}
