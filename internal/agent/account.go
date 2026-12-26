package agent

import (
	"context"
	"errors"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type AccountActions struct {
	Login  func(context.Context, Command, Runtime, func(string) error) ([]Model, error)
	Logout func(context.Context, Command, Runtime) error
}

var ErrSignInRequired = errors.New("请在 Agent 扩展中登录账号")

var errChanging = errors.New("Agent 正在切换模型来源，请稍后重试")

// Authentication runs outside the runner lock. Keep the current source usable
// until the browser flow succeeds, then only replace an idle driver.
func (r *Runner) SetSource(ctx context.Context, id, action string, open func(string) error) error {
	def := r.definitions[id]
	if def.Account == nil {
		return errors.New("该 Agent 不支持账号登录")
	}
	cmd, err := resolveCommand(r.options.Home, id)
	if err != nil {
		return err
	}
	var models []Model
	switch action {
	case "account":
		if models, err = def.Account.Login(ctx, cmd, r.options.Runtime, open); err != nil {
			return err
		}
	case "provider", "logout":
	default:
		return errors.New("无效的模型来源")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.closed || r.active[id] != 0 || r.changing[id] {
		r.mu.Unlock()
		return errors.New("Agent 正在处理任务，请稍后切换模型来源")
	}
	r.changing[id] = true
	r.reset(id)
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.changing, id); r.mu.Unlock() }()
	if action == "logout" {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		err := def.Account.Logout(ctx, cmd, r.options.Runtime)
		r.mu.Lock()
		r.discovered[id] = nil
		r.mu.Unlock()
		return err
	}
	if err := config.SetAgentAccount(r.options.Home, id, action == "account"); err != nil {
		return err
	}
	if action == "account" {
		r.mu.Lock()
		r.discovered[id] = models
		r.mu.Unlock()
	}
	return nil
}
