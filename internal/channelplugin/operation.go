package channelplugin

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errUnchanged = errors.New("已是最新版本")

type Operation struct {
	Unchanged   bool   `json:"unchanged"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	Stage       string `json:"stage"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt"`
	Error       string `json:"error"`
	Cancellable bool   `json:"cancellable"`
}

type operationState struct {
	mu      sync.Mutex
	values  map[string]Operation
	cancel  context.CancelFunc
	changed func()
}

func (s *Store) OnChange(fn func()) {
	s.operations.mu.Lock()
	s.operations.changed = fn
	s.operations.mu.Unlock()
}

func (s *Store) Operation(id string) Operation {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	return s.operations.values[id]
}

func (s *Store) changeOperation(id string, update func(*Operation) error) error {
	s.operations.mu.Lock()
	val := s.operations.values[id]
	if err := update(&val); err != nil {
		s.operations.mu.Unlock()
		return err
	}
	if s.operations.values == nil {
		s.operations.values = map[string]Operation{}
	}
	s.operations.values[id] = val
	changed := s.operations.changed
	s.operations.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) stage(ctx context.Context, id, stage string) error {
	return s.changeOperation(id, func(v *Operation) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		v.Stage, v.Cancellable = stage, stage != "activating" && stage != "removing"
		return nil
	})
}

func (s *Store) Cancel(id string) error {
	return s.changeOperation(id, func(v *Operation) error {
		if v.Status != "running" || !v.Cancellable {
			return errors.New("当前安装不能取消")
		}
		v.Cancellable, v.Stage = false, "cancelling"
		s.operations.cancel()
		return nil
	})
}

func (s *Store) operate(ctx context.Context, id, action string, run func(context.Context) error) error {
	if !s.mu.TryLock() {
		return errors.New("已有扩展安装操作正在进行")
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_ = s.changeOperation(id, func(v *Operation) error {
		*v = Operation{Action: action, Status: "running", Stage: "preparing", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Cancellable: action != "uninstall"}
		s.operations.cancel = cancel
		return nil
	})
	err := run(ctx)
	s.invalidateStatuses()
	_ = s.changeOperation(id, func(v *Operation) error {
		s.operations.cancel = nil
		v.Cancellable, v.FinishedAt, v.Status = false, time.Now().UTC().Format(time.RFC3339Nano), "completed"
		if errors.Is(err, errUnchanged) {
			v.Unchanged = true
			err = nil
		} else if errors.Is(err, context.Canceled) {
			v.Status, v.Error = "cancelled", ""
		} else if err != nil {
			v.Status, v.Error = "failed", err.Error()
		}
		return nil
	})
	return err
}
