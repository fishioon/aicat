package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type AccountActions struct {
	ID, Name string
	Login    func(context.Context, Command, Runtime, func(string) error) ([]Model, error)
	Logout   func(context.Context, Command, Runtime) error
}

type NativeAccount struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Linked    bool   `json:"linked"`
	Checking  bool   `json:"checking"`
	Available bool   `json:"available"`
}

func (r *Runner) NativeAccount(id string, s config.Extension) *NativeAccount {
	if r == nil || r.definitions[id].Account == nil {
		return nil
	}
	a := r.definitions[id].Account
	out := &NativeAccount{ID: a.ID, Name: a.Name, Linked: s.AccountSession != ""}
	if out.Linked {
		r.mu.Lock()
		models, checked := r.discovered[id]
		r.mu.Unlock()
		out.Checking, out.Available = !checked, len(models) > 0
	}
	return out
}

var ErrSignInRequired = errors.New("请在 Agent 扩展中重新登录账号")

var errChanging = errors.New("Agent 正在切换模型来源，请稍后重试")

// Authentication runs outside the runner lock. Keep the current source usable
// until the browser flow succeeds, then only replace an idle driver.
func (r *Runner) AgentAccount(ctx context.Context, id, action string, open func(string) error) error {
	cmd, err := r.resolveCommand(id)
	if err != nil {
		return err
	}
	actions := r.definitions[id].Account
	if actions == nil {
		return errors.New("该 Agent 不支持账号登录")
	}
	var session string
	var models []Model
	switch action {
	case "login":
		session = rand.Text()
		if models, err = actions.Login(ctx, cmd, r.options.Runtime, open); err != nil {
			return err
		}
		if len(models) == 0 {
			return errors.New("账号没有可用模型")
		}
	case "logout":
	default:
		return errors.New("无效的模型来源")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	release, err := r.beginChange(id)
	if err != nil {
		return err
	}
	defer release()
	r.mu.Lock()
	r.closeDriver(driverKey{id, true})
	r.mu.Unlock()
	if action == "logout" {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := actions.Logout(ctx, cmd, r.options.Runtime); err != nil {
			return err
		}
		r.rememberModels(id, nil)
	}
	if err := config.SetAgentAccount(r.options.Home, id, session); err != nil {
		return err
	}
	r.mu.Lock()
	r.discovered[id] = models
	r.mu.Unlock()
	return nil
}

// RefreshAccount checks a native login without opening a browser.
func (r *Runner) RefreshAccount(ctx context.Context, id string) error {
	release := r.acquire(id)
	if release == nil {
		return errChanging
	}
	defer release()
	cmd, err := r.resolveCommand(id)
	if err != nil {
		return err
	}
	if r.definitions[id].Account == nil || cmd.Settings.AccountSession == "" {
		return ErrSignInRequired
	}
	cmd.ModelAPI = ""
	cmd.AccountSession = cmd.Settings.AccountSession
	models, err := r.listModels(ctx, id, cmd, r.options.Home)
	if ctx.Err() == nil {
		r.rememberModels(id, models)
	}
	return err
}
