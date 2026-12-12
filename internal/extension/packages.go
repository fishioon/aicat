package extension

import (
	"context"
	"errors"
	"fmt"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/messages"
)

func packageExtension(descriptor channelplugin.Descriptor) Extension {
	return Extension{PackageSource: "registry", PackageFormat: descriptor.Format, ID: descriptor.ID, Name: descriptor.Name, Summary: descriptor.Summary, Lede: descriptor.Summary, Categories: []string{"消息渠道"}, Registry: descriptor.Registry, Package: descriptor.Package, Version: descriptor.Version, Publisher: descriptor.Publisher}
}

func (h *Host) registered() []*Item {
	h.itemsMu.RLock()
	defer h.itemsMu.RUnlock()
	return append([]*Item{}, h.items...)
}

func (h *Host) SourceInstallation() channelplugin.Operation {
	return h.plugins.Operation(channelplugin.SourceOperationID)
}

func (h *Host) CancelSourceInstallation() error {
	return h.plugins.Cancel(channelplugin.SourceOperationID)
}

func (h *Host) InstallSource(ctx context.Context, request channelplugin.SourceRequest) (string, error) {
	if !h.packageMu.TryLock() {
		return "", errors.New("正在登记其他渠道包")
	}
	defer h.packageMu.Unlock()
	var unlock func()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	operationCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	defer func() { stop(); cancel() }()
	d, err := h.plugins.InstallSource(operationCtx, request, func(d channelplugin.Descriptor) error {
		if it := h.find(d.ID); it != nil {
			if it.Package == "" || it.Package != d.Package || it.PackageFormat != d.Format {
				return errors.New("扩展标识已被其他包或内置扩展占用")
			}
			if !it.mu.TryLock() {
				return errors.New("扩展正在执行其他操作")
			}
			unlock = it.mu.Unlock
			if it.on.Load() {
				return errors.New("请先停用渠道插件")
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if h.find(d.ID) == nil {
		if err := h.addChannel(d); err != nil {
			return "", err
		}
	}
	h.notifyRooms()
	return d.ID, nil
}

func (h *Host) addChannel(descriptor channelplugin.Descriptor) error {
	if h.find(descriptor.ID) != nil {
		return fmt.Errorf("扩展 ID 重复：%s", descriptor.ID)
	}
	channel := messages.New(h.home, descriptor, platformEndpoint(), h.runner, h.notifyChange, h.notifyRooms)
	h.itemsMu.Lock()
	h.items = append(h.items, &Item{Extension: packageExtension(descriptor), channel: channel})
	h.itemsMu.Unlock()
	return nil
}
