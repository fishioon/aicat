package workscreen

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestWorkScreenLifecycle(t *testing.T) {
	var calls []string
	var fail string
	locked := false
	m := manager{
		acquire: func() (func(), error) {
			if locked {
				t.Fatal("attempted to acquire the display twice")
			}
			locked = true
			return func() { locked = false }, nil
		},
		step: func(op, bundle string) (result, error) {
			calls = append(calls, op)
			if op == fail {
				return result{}, errors.New("failure")
			}
			return result{}, nil
		},
	}
	change := func(op string) error { return m.change(context.Background(), op, "example.app") }

	fail = "configure"
	if change("start") == nil || locked || !slices.Equal(calls, []string{"prepare", "create", "configure", "restore", "observe-restored", "check-empty", "destroy", "recover"}) {
		t.Fatal("failed creation must undo the display before releasing control", calls)
	}
	calls = nil
	fail = "move"
	if change("start") == nil || !locked || change("start") == nil {
		t.Fatal("partial move must keep the original session")
	}
	fail = ""
	if err := change("move"); err != nil {
		t.Fatal(err)
	}
	fail = "restore"
	if change("stop") == nil || !locked || slices.Contains(calls, "destroy") {
		t.Fatal("retained display needed for recovery", calls)
	}
	fail = ""
	if err := change("stop"); err != nil || locked {
		t.Fatal("close retry", err)
	}
}
