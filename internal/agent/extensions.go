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
	Settings           config.Extension
	sharedSessions     map[string]string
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
	if plugin.Agent.Protocol == "cli" {
		cmd.Command, cmd.Args = plugin.Entry, nil
	}
	cfg, err := config.Load(home)
	if err != nil {
		return Command{}, err
	}
	cmd.Settings = cfg.Extensions[id]
	for _, pkg := range agentcatalog.Packages() {
		if s := cfg.Extensions[pkg.ID]; pkg.ID != id && pkg.ProviderID != "" && s.AccountShared && s.AccountSession != "" {
			if cmd.sharedSessions == nil {
				cmd.sharedSessions = make(map[string]string)
			}
			cmd.sharedSessions[pkg.ProviderID] = s.AccountSession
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
	r.closeDriver(driverKey{id, true})
	r.closeDriver(driverKey{id, false})
}

func (r *Runner) closeDriver(key driverKey) {
	if d := r.drivers[key]; d != nil {
		delete(r.drivers, key)
		d.Close()
	}
}

// A native client can load its API catalog only at process start. Invalidate
// that client on a scope change without discarding the signed-in catalog.
func (r *Runner) ChangeProvider(id string, save func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active[id] > 0 || r.changing[id] {
		return errors.New("Agent 正在处理任务，请稍后切换模型来源")
	}
	if err := save(); err != nil {
		return err
	}
	r.closeDriver(driverKey{id, false})
	return nil
}

func (r *Runner) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for key := range r.drivers {
		r.reset(key.id)
	}
}

type driverKey struct {
	id      string
	account bool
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
	key := driverKey{id, cmd.AccountSession != ""}
	if r.drivers[key] == nil {
		runtime := r.options.Runtime
		runtime.UseAccount = cmd.AccountSession != ""
		if !runtime.UseAccount {
			runtime.ProviderID = cmd.Settings.Provider
		}
		r.drivers[key] = def.New(runtime)
	}
	return r.drivers[key], def, nil
}

type subscriber interface {
	Unsubscribe(context.Context, string) error
}

func (r *Runner) unsubscribe(ctx context.Context, previous SessionState) error {
	r.mu.Lock()
	d, ok := r.drivers[driverKey{previous.Agent, previous.AccountSession != ""}].(subscriber)
	r.mu.Unlock()
	if !ok {
		return nil
	}
	return d.Unsubscribe(ctx, previous.ThreadID)
}
