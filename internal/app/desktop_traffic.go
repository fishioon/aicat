//go:build !nogui

package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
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
	page, sub, err := d.app.r.traffic.Watch(ctx, traffic.Query{Limit: 2000})
	if err != nil {
		return err
	}
	defer func() {
		if sub != nil {
			sub.Close()
		}
	}()
	previous := make(map[traffic.ID]uint64)
	publish := func(page traffic.Page, reset bool) error {
		batch := TrafficBatch{Reset: reset, Items: []traffic.Summary{}, Removed: []traffic.ID{}, SentAt: time.Now().UnixMilli()}
		next := make(map[traffic.ID]uint64, len(page.Items))
		for _, r := range page.Items {
			next[r.ID] = r.Revision
			if reset || previous[r.ID] != r.Revision {
				batch.Items = append(batch.Items, r)
			}
		}
		for id := range previous {
			if _, exists := next[id]; !exists {
				batch.Removed = append(batch.Removed, id)
			}
		}
		previous = next
		if !reset && len(batch.Items) == 0 && len(batch.Removed) == 0 {
			return nil
		}
		slices.SortFunc(batch.Items, func(a, b traffic.Summary) int { return cmp.Compare(a.ID, b.ID) })
		return send(batch)
	}
	if err = publish(page, true); err != nil {
		return err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, open := <-sub.Changes:
			if !open {
				if !errors.Is(sub.Err(), traffic.ErrSlowSubscriber) {
					return sub.Err()
				}
				page, sub, err = d.app.r.traffic.Watch(ctx, traffic.Query{Limit: 2000})
				if err != nil {
					return err
				}
				if err = publish(page, true); err != nil {
					return err
				}
				dirty = false
				continue
			}
			dirty = true
		case <-ticker.C:
			if !dirty {
				continue
			}
			page, err = d.app.r.traffic.List(ctx, traffic.Query{Limit: 2000})
			if err != nil {
				return err
			}
			if err = publish(page, false); err != nil {
				return err
			}
			dirty = false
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
