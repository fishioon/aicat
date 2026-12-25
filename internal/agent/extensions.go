package agent

import (
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func RoomAgents(home string, execution config.MessageExecution) []config.MessageAgent {
	list := execution.Agents()
	for _, d := range channelplugin.New(home).Statuses() {
		if d.Format != channelplugin.AgentFormat || !d.Installed || d.ID == config.DefaultMessageAgent {
			continue
		}
		if _, ok := execution.ACPAgents[d.ID]; !ok {
			list = append(list, config.MessageAgent{ID: d.ID, Name: d.Name})
		}
	}
	slices.SortFunc(list[1:], func(a, b config.MessageAgent) int { return strings.Compare(a.ID, b.ID) })
	return list
}

func ResolveACP(home string, execution config.MessageExecution, id string) (config.ACPCommand, error) {
	if cmd, ok := execution.ACPAgents[id]; ok {
		return cmd, nil
	}
	plugin, err := channelplugin.New(home).ResolveAgent(id)
	if err != nil || plugin.Agent.Protocol != "acp" {
		return execution.ACPCommand(id)
	}
	rt, err := channelplugin.RuntimeDir()
	if err != nil {
		return config.ACPCommand{}, err
	}
	args := append([]string{"--no-install", "--no-env-file", plugin.Entry}, plugin.Agent.Args...)
	return config.ACPCommand{Command: channelplugin.BunPath(rt), Args: args, RoomArgs: plugin.Agent.RoomArgs}, nil
}

// A session holds its package from resolution through the final response.
func (r *Runner) acquire(id string) func() {
	r.mu.Lock()
	r.active[id]++
	r.mu.Unlock()
	return sync.OnceFunc(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.active[id]--
		if r.active[id] == 0 {
			delete(r.active, id)
			if id == config.DefaultMessageAgent && r.reload {
				r.resetCodex()
			}
		}
	})
}

func (r *Runner) UninstallAgent(id string, remove func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[id] > 0 {
		return errors.New("Agent 正在处理消息，请稍后再卸载")
	}
	if id == config.DefaultMessageAgent {
		r.resetCodex()
	}
	return remove()
}

func (r *Runner) ReloadCodex() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[config.DefaultMessageAgent] > 0 {
		r.reload = true
		return
	}
	r.resetCodex()
}

func (r *Runner) resetCodex() {
	r.reload = false
	c := r.codex
	c.mu.Lock()
	if !c.managed || c.client == nil {
		c.mu.Unlock()
		return
	}
	client := c.client
	c.client, c.loaded = nil, nil
	c.mu.Unlock()
	client.stop()
}
