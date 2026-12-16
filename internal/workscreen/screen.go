// Package workscreen manages one temporary display in the desktop process.
package workscreen

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Application struct {
	BundleID string `json:"bundleID"`
	Name     string `json:"name"`
}

type WorkScreen struct {
	Supported     bool          `json:"supported"`
	Accessibility bool          `json:"accessibility"`
	Session       bool          `json:"session"`
	Ready         bool          `json:"ready"`
	Apps          []Application `json:"apps"`
	Selected      Application   `json:"selected"`
	Windows       int           `json:"windows"`
	Problem       string        `json:"problem,omitempty"`
}

type result struct {
	WorkScreen
	Error string `json:"error"`
}

type manager struct {
	mu      sync.Mutex
	step    func(string, string) (result, error)
	acquire func() (func(), error)
	release func()
	problem string
}

var desktop = manager{step: nativeStep, acquire: lockDesktop}

func Status() (WorkScreen, error) {
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	s, err := desktop.step("status", "")
	s.Problem = desktop.problem
	return s.WorkScreen, err
}

func Change(ctx context.Context, operation, bundle string) error {
	return desktop.change(ctx, operation, bundle)
}

func (m *manager) change(ctx context.Context, operation, bundle string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	defer func() {
		m.problem = ""
		if err != nil {
			m.problem = err.Error()
		}
	}()
	switch operation {
	case "start":
		if bundle == "" {
			return errors.New("请选择运行中的应用")
		}
		if m.release != nil {
			return errors.New("请先关闭当前工作屏，再选择应用")
		}
		unlock, err := m.acquire()
		if err != nil {
			return err
		}
		if _, err = m.step("prepare", bundle); err != nil {
			unlock()
			return err
		}
		m.release = unlock
		for _, step := range []string{"create", "configure"} {
			if _, err = m.step(step, ""); err != nil {
				return errors.Join(err, m.stop())
			}
		}
	case "move":
		if m.release == nil {
			return errors.New("请先开启工作屏")
		}
	case "stop":
		return m.stop()
	default:
		return errors.New("未知工作屏操作")
	}
	if _, err = m.step("move", ""); err != nil {
		return err
	}
	return m.observe(false)
}

func (m *manager) observe(restoring bool) error {
	deadline := time.Now().Add(4 * time.Second)
	var nextMove time.Time
	check := "observe-moved"
	if restoring {
		check = "observe-restored"
	}
	for {
		if restoring && time.Now().After(nextMove) {
			if _, err := m.step("restore", ""); err != nil {
				return err
			}
			// Let AppKit settle before issuing another move.
			nextMove = time.Now().Add(500 * time.Millisecond)
		}
		_, err := m.step(check, "")
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *manager) stop() error {
	if m.release == nil {
		return nil
	}
	if err := m.observe(true); err != nil {
		return err
	}
	for _, step := range []string{"check-empty", "destroy", "recover"} {
		if _, err := m.step(step, ""); err != nil {
			return err
		}
	}
	m.release()
	m.release = nil
	return nil
}
