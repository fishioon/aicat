package agent

import (
	"context"
	"errors"
	"sync"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
)

type Command struct {
	AccountSession     string
	Command            string
	Args, RoomArgs     []string
	ModelAPI, Protocol string
}

func resolveCommand(home, id string) (Command, error) {
	plugin, err := channelplugin.New(home).ResolveAgent(id)
	if err != nil {
		return Command{}, err
	}
	rt, err := channelplugin.RuntimeDir()
	if err != nil {
		return Command{}, err
	}
	args := append([]string{"--no-install", "--no-env-file", plugin.Entry}, plugin.Agent.Args...)
	cmd := Command{Command: channelplugin.BunPath(rt), Args: args, RoomArgs: plugin.Agent.RoomArgs, ModelAPI: plugin.Agent.ModelAPI, Protocol: plugin.Agent.Protocol}
	if spec, ok := agentcatalog.Lookup(id); ok && spec.SupportsAccount {
		cfg, err := config.Load(home)
		if err != nil {
			return Command{}, err
		}
		cmd.AccountSession = cfg.Extensions[id].AccountSession
		if cmd.AccountSession != "" {
			cmd.ModelAPI = ""
		}
	}
	return cmd, nil
}

// Hold the installed package during model discovery and for the lifetime of a session.
func (r *Runner) acquire(id string) func() {
	r.mu.Lock()
	if r.changing[id] || r.closed {
		r.mu.Unlock()
		return nil
	}
	r.active[id]++
	r.mu.Unlock()
	return sync.OnceFunc(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.active[id]--
		if r.active[id] == 0 {
			delete(r.active, id)
			if r.reload[id] {
				r.reset(id)
			}
		}
	})
}

func (r *Runner) UninstallAgent(id string, remove func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[id] > 0 || r.changing[id] {
		return errors.New("Agent 正在处理消息，请稍后再卸载")
	}
	r.reset(id)
	return remove()
}

func (r *Runner) Reload(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[id] > 0 {
		r.reload[id] = true
		return
	}
	r.reset(id)
}

func (r *Runner) reset(id string) {
	delete(r.reload, id)
	delete(r.discovered, id)
	if d := r.drivers[id]; d != nil {
		delete(r.drivers, id)
		d.Close()
	}
}

func (r *Runner) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for id := range r.drivers {
		r.reset(id)
	}
}

func (r *Runner) driver(id string, cmd Command) (Driver, Definition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, Definition{}, errors.New("Agent 已停止")
	}
	if cmd.Protocol == "acp" {
		return acpDriver{r.options.Runtime}, Definition{}, nil
	}
	def, ok := r.definitions[id]
	if !ok || def.New == nil {
		return nil, Definition{}, errors.New("Agent 扩展缺少协议驱动")
	}
	if r.drivers[id] == nil {
		runtime := r.options.Runtime
		runtime.UseAccount = cmd.AccountSession != ""
		r.drivers[id] = def.New(runtime)
	}
	return r.drivers[id], def, nil
}

type subscriber interface {
	Unsubscribe(context.Context, string) error
}

func (r *Runner) unsubscribe(ctx context.Context, previous SessionState) error {
	r.mu.Lock()
	d, ok := r.drivers[previous.Agent].(subscriber)
	r.mu.Unlock()
	if !ok {
		return nil
	}
	return d.Unsubscribe(ctx, previous.ThreadID)
}
