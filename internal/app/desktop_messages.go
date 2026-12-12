//go:build !nogui

package app

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/messages"
)

func (d *Desktop) ConfigureMessageChannel(ctx context.Context, id string, account messages.AccountConfig) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return d.app.r.extensions.ConfigureMessageChannel(ctx, id, account)
}

func (d *Desktop) RecentMessages(ctx context.Context, id string) ([]messages.Record, error) {
	if !d.available() {
		return nil, errNotReady
	}
	return d.app.r.extensions.RecentMessages(id)
}

func (d *Desktop) SendMessage(ctx context.Context, channel string, event messages.Event) (messages.Receipt, error) {
	a := d.app
	if !d.available() || a.pending.Load() {
		return messages.Receipt{}, errNotReady
	}
	if event.Source != "aicat-ui://desktop" {
		return messages.Receipt{}, errors.New("无效发送来源")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return a.r.extensions.SendMessage(ctx, channel, event)
}

func (d *Desktop) ReadExtensionConfig(ctx context.Context, id string) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !d.available() {
		return nil, errNotReady
	}
	return d.app.r.extensions.ReadConfig(id)
}

func (d *Desktop) OpenMessageLogs(ctx context.Context, id string) error {
	return d.mutate(ctx, func() error {
		dir, err := d.app.r.extensions.MessageLogDir(id)
		if err != nil {
			return err
		}
		info, err := os.Stat(dir)
		if os.IsNotExist(err) {
			return errors.New("尚无消息日志")
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("消息日志目录不可用")
		}
		return openMessageLogs(dir)
	})
}

func (d *Desktop) changePackage(ctx context.Context, id string, change func(*extension.Host, context.Context, string) error) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return change(d.app.r.extensions, ctx, id)
}

func (d *Desktop) InstallExtension(ctx context.Context, id string) error {
	return d.changePackage(ctx, id, (*extension.Host).Install)
}

func (d *Desktop) UpdateExtension(ctx context.Context, id string) error {
	return d.changePackage(ctx, id, (*extension.Host).Update)
}

func (d *Desktop) UninstallExtension(ctx context.Context, id string) error {
	return d.changePackage(ctx, id, (*extension.Host).Uninstall)
}

func (d *Desktop) CancelExtensionInstallation(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.available() {
		return errNotReady
	}
	return d.app.r.extensions.CancelInstallation(id)
}
