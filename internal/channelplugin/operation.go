package channelplugin

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Operation struct {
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
	cancel  context.CancelFunc // operate holds Store.mu for the only running operation.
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
	value := s.operations.values[id]
	if err := update(&value); err != nil {
		s.operations.mu.Unlock()
		return err
	}
	if s.operations.values == nil {
		s.operations.values = make(map[string]Operation)
	}
	s.operations.values[id] = value
	changed := s.operations.changed
	s.operations.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) stage(ctx context.Context, id, stage string) error {
	return s.changeOperation(id, func(value *Operation) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		value.Stage = stage
		value.Cancellable = stage != "activating" && stage != "removing"
		return nil
	})
}

func (s *Store) Cancel(id string) error {
	return s.changeOperation(id, func(value *Operation) error {
		if value.Status != "running" || !value.Cancellable {
			return errors.New("当前安装不能取消")
		}
		value.Cancellable = false
		value.Stage = "cancelling"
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
	s.changeOperation(id, func(value *Operation) error {
		*value = Operation{Action: action, Status: "running", Stage: "preparing", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Cancellable: action != "uninstall"}
		s.operations.cancel = cancel
		return nil
	})
	err := run(ctx)
	s.invalidateStatuses()
	s.changeOperation(id, func(value *Operation) error {
		s.operations.cancel = nil
		value.Cancellable = false
		value.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		value.Status = "completed"
		if err != nil {
			value.Status = "failed"
			value.Error = err.Error()
			if errors.Is(err, context.Canceled) {
				value.Status = "cancelled"
				value.Error = ""
			}
		}
		return nil
	})
	return err
}
