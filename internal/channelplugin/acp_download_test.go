package channelplugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestACPDownload(t *testing.T) {
	failed := errors.New("download failed")
	for _, tc := range []struct {
		name                string
		first, second       time.Duration
		firstErr, secondErr error
		wantErr             error
		calls               int32
		backup              bool
	}{
		{"fast", 0, 0, nil, nil, nil, 1, false},
		{"immediate error", 0, 0, failed, nil, failed, 1, false},
		{"fresh connection wins", time.Hour, time.Second, nil, nil, nil, 2, true},
		{"original wins", 70 * time.Second, time.Hour, nil, nil, nil, 2, false},
		{"backup fails", 70 * time.Second, 0, nil, failed, nil, 2, false},
		{"original fails", 70 * time.Second, 20 * time.Second, failed, nil, nil, 2, true},
		{"both fail", 70 * time.Second, 0, failed, failed, failed, 2, false},
		{"shared deadline", time.Hour, time.Hour, nil, nil, context.DeadlineExceeded, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			original, err := os.MkdirTemp(parent, ".source-")
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				var calls, active atomic.Int32
				dir, err := downloadACP(ctx, original, func(ctx context.Context, path string) error {
					calls.Add(1)
					active.Add(1)
					defer active.Add(-1)
					delay, problem := tc.first, tc.firstErr
					if path != original {
						delay, problem = tc.second, tc.secondErr
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(delay):
						return problem
					}
				})
				if !errors.Is(err, tc.wantErr) || calls.Load() != tc.calls || active.Load() != 0 {
					t.Fatalf("error=%v calls=%d active=%d", err, calls.Load(), active.Load())
				}
				if err == nil && (dir != original) != tc.backup {
					t.Fatalf("unexpected winner %s", dir)
				}
				entries, err := os.ReadDir(parent)
				if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(dir) {
					t.Fatalf("remaining stages: %v %v", entries, err)
				}
			})
		})
	}
}
