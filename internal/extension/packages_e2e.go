//go:build e2e

package extension

import (
	"context"
	"errors"
	"os"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/messages"
)

func platformEndpoint() string { return os.Getenv("AICAT_E2E_WECOM_URL") }

func (h *Host) ChannelTasks(id string) ([]messages.Task, error) {
	if it := h.find(id); it != nil && it.channel != nil {
		return it.channel.RecentTasks()
	}
	return nil, errors.New("没有这个消息渠道")
}

func (h *Host) InstallChannelPackage(ctx context.Context, d channelplugin.Descriptor) error {
	if d.Format != "aicat" {
		return errors.New("手动安装仅接受声明 aicat 渠道 API 的 NPM 包")
	}
	if !h.packageMu.TryLock() {
		return errors.New("正在登记其他渠道包")
	}
	defer h.packageMu.Unlock()
	it := h.find(d.ID)
	if it != nil {
		if it.on.Load() {
			return errors.New("请先停用渠道插件")
		}
		if it.channel == nil {
			return errors.New("扩展标识已被内置扩展占用")
		}
	}
	if err := h.plugins.Register(d); err != nil {
		return err
	}
	if it != nil {
		if it.channel.Installed() {
			return h.Update(ctx, d.ID)
		}
		return h.Install(ctx, d.ID)
	}
	if err := h.addChannel(d); err != nil {
		return err
	}
	h.notifyChange()
	return h.Install(ctx, d.ID)
}
