package extension

import (
	"context"
	"errors"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/codex"
)

func NewAgentRunner(options agent.Options) *agent.Runner {
	return agent.New(options, nativeDrivers())
}

func nativeDrivers() map[string]agent.Definition {
	return map[string]agent.Definition{
		codex.ID: codex.Definition(),
	}
}

func (h *Host) saveAgentSetting(ctx context.Context, id string, save func() error) error {
	it := h.find(id)
	if it == nil || it.PackageFormat != channelplugin.AgentFormat {
		return errors.New("请选择已安装的 Agent")
	}
	if !it.mu.TryLock() {
		return errors.New("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if _, err := h.plugins.ResolveAgent(id); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := save(); err != nil {
		return err
	}
	h.notifyRooms()
	return nil
}

func (h *Host) SetDefaultAgent(ctx context.Context, id string) error {
	return h.saveAgentSetting(ctx, id, func() error { return config.SetDefaultAgent(h.home, id) })
}

func (h *Host) SetAgentDefaultModel(ctx context.Context, id, model string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		if model != "" {
			if err := h.runner.ValidateModel(ctx, id, h.home, model); err != nil {
				return err
			}
		}
		return config.SetAgentDefaultModel(h.home, id, model)
	})
}

func (h *Host) SetAgentSource(ctx context.Context, id, source string, open func(string) error) error {
	return h.saveAgentSetting(ctx, id, func() error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		it := h.find(id)
		it.loginCancel.Store(&cancel)
		defer it.loginCancel.Store(nil)
		return h.runner.SetSource(ctx, id, source, open)
	})
}

func (h *Host) CancelAgentLogin(id string) {
	if it := h.find(id); it != nil {
		if cancel := it.loginCancel.Load(); cancel != nil {
			(*cancel)()
		}
	}
}
