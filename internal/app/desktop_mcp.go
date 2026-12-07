//go:build !nogui

package app

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/mcphub"
)

func (d *Desktop) MCPServices(ctx context.Context) ([]mcphub.MCPServiceState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := d.app
	if !a.ready.Load() || a.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	return a.r.mcpGateway.List()
}

func (d *Desktop) TestMCPService(ctx context.Context, in mcphub.MCPServiceInput) (mcphub.MCPServiceProbe, error) {
	if err := ctx.Err(); err != nil {
		return mcphub.MCPServiceProbe{}, err
	}
	a := d.app
	if !a.ready.Load() || a.quitting.Load() {
		return mcphub.MCPServiceProbe{}, errors.New("应用尚未就绪或正在退出")
	}
	return a.r.mcpGateway.Probe(ctx, in)
}

func (d *Desktop) SaveMCPService(ctx context.Context, in mcphub.MCPServiceInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	if !a.ready.Load() || a.pending.Load() || a.quitting.Load() {
		return errors.New("应用尚未就绪或正在退出")
	}
	defer a.notifyState()
	return a.r.mcpGateway.Save(ctx, in)
}

func (d *Desktop) SetMCPServiceEnabled(ctx context.Context, name string, enabled bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	if !a.ready.Load() || a.pending.Load() || a.quitting.Load() {
		return errors.New("应用尚未就绪或正在退出")
	}
	defer a.notifyState()
	return a.r.mcpGateway.SetEnabled(ctx, name, enabled)
}

func (d *Desktop) DeleteMCPService(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	if !a.ready.Load() || a.pending.Load() || a.quitting.Load() {
		return errors.New("应用尚未就绪或正在退出")
	}
	defer a.notifyState()
	return a.r.mcpGateway.Delete(name)
}
