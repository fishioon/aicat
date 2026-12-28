package agent

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

// GatewaySetup adapts a trusted ACP package's native launch configuration.
type GatewaySetup func(cmd *exec.Cmd, home, baseURL, model string) (cleanup func(), err error)

type Command struct {
	ConfigureGateway   GatewaySetup
	NetworkEnv         []string
	ACP                *channelplugin.ACPLaunch
	AgentID            string
	Settings           config.Extension
	AccountSession     string
	Command            string
	Args, RoomArgs     []string
	ModelAPI, Protocol string
}

// Inherited lowercase proxy settings take precedence in some CLI runtimes.
func (c Command) ConfigureNetwork(p *exec.Cmd) {
	if len(c.NetworkEnv) == 0 {
		return
	}
	env := slices.DeleteFunc(p.Environ(), func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS", "NODE_USE_ENV_PROXY", "CODEX_CA_CERTIFICATE":
			return true
		}
		return false
	})
	p.Env = append(env, c.NetworkEnv...)
}

func (r *Runner) Plugins() *channelplugin.Store { return r.plugins }

func (r *Runner) resolveCommand(id string) (Command, error) {
	home := r.options.Home
	plugin, err := r.plugins.ResolveAgent(id)
	if err != nil {
		return Command{}, err
	}
	rt, err := channelplugin.RuntimeDir()
	if err != nil {
		return Command{}, err
	}
	args := append([]string{"--no-install", "--no-env-file", plugin.Entry}, plugin.Agent.Args...)
	cmd := Command{
		AgentID: id, ACP: plugin.ACP, Protocol: plugin.Agent.Protocol,
		ConfigureGateway: r.definitions[id].ConfigureGateway, ModelAPI: plugin.Agent.ModelAPI,
		Command: channelplugin.BunPath(rt), Args: args, RoomArgs: plugin.Agent.RoomArgs,
	}
	cfg, err := config.Load(home)
	if err != nil {
		return Command{}, err
	}
	if r.options.AgentNetwork != nil {
		cmd.NetworkEnv = r.options.AgentNetwork(id)
	}
	cmd.Settings = cfg.Extensions[id]
	cmd.ModelAPI = cmd.ACP.ModelAPI(cmd.Settings, cmd.ModelAPI)
	return cmd, nil
}

func (r *Runner) beginChange(id string) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.changing[id] || r.active[id] != 0 {
		return nil, errors.New("Agent 正在处理任务，请稍后重试")
	}
	r.changing[id] = true
	return func() { r.mu.Lock(); defer r.mu.Unlock(); delete(r.changing, id) }, nil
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
