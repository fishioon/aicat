//go:build e2e

package extension

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/channelplugin"
)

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
	if err := h.addPackage(d); err != nil {
		return err
	}
	h.notifyChange()
	return h.Install(ctx, d.ID)
}
