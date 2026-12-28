package channelplugin

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// A slow CDN connection can consume the whole installation deadline. Give a
// pinned, script-free ACP download one fresh connection after a minute. Bun
// reuses completed downloads, but each attempt owns its install tree. The
// caller owns the returned tree and runs the ACP probe only once.
func downloadACP(ctx context.Context, stage string, add func(context.Context, string) error) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		dir string
		err error
	}
	done := make(chan result, 2)
	run := func(dir string) { done <- result{dir, add(ctx, dir)} }
	go run(stage)
	select {
	case r := <-done:
		return r.dir, r.err
	case <-time.After(time.Minute):
		if ctx.Err() != nil {
			return stage, (<-done).err
		}
	}

	other, err := os.MkdirTemp(filepath.Dir(stage), ".source-")
	if err != nil {
		return stage, (<-done).err
	}
	go run(other)
	first := <-done
	if first.err == nil {
		cancel()
	}
	second := <-done
	if first.err != nil && second.err == nil {
		first, second = second, first
	}
	os.RemoveAll(second.dir)
	return first.dir, first.err
}
