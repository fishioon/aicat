//go:build e2e

package extension

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/channelplugin"
)

func (h *Host) InstallChannelPackage(ctx context.Context, descriptor channelplugin.Descriptor) error {
	if descriptor.Format != "aicat" {
		return errors.New("手动安装仅接受声明 aicat 渠道 API 的 NPM 包")
	}
	if !h.packageMu.TryLock() {
		return errors.New("正在登记其他渠道包")
	}
	defer h.packageMu.Unlock()
	it := h.find(descriptor.ID)
	if it != nil {
		if it.on.Load() {
			return errors.New("请先停用渠道插件")
		}
		if it.parts.Messages == nil {
			return errors.New("扩展标识已被内置扩展占用")
		}
	}
	if err := h.plugins.Register(descriptor); err != nil {
		return err
	}
	if it != nil {
		if it.parts.Messages.Installed() {
			return h.Update(ctx, descriptor.ID)
		}
		return h.Install(ctx, descriptor.ID)
	}
	if err := h.addChannel(descriptor); err != nil {
		return err
	}
	h.notifyChange()
	return h.Install(ctx, descriptor.ID)
}
