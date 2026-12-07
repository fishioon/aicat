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

func (d *Desktop) TestMCPService(ctx context.Context, in mcphub.MCPServiceInput) (result mcphub.MCPServiceProbe, err error) {
	err = d.mutate(ctx, func() error {
		if !d.app.r.extensions.Enabled(mcphub.ID) {
			return errors.New("请先启用 MCP 扩展")
		}
		result, err = d.app.r.mcpGateway.Probe(ctx, in)
		return err
	})
	return
}

func (d *Desktop) SaveMCPService(ctx context.Context, in mcphub.MCPServiceInput) error {
	return d.mutate(ctx, func() error {
		if !d.app.r.extensions.Enabled(mcphub.ID) {
			return errors.New("请先启用 MCP 扩展")
		}
		return d.app.r.mcpGateway.Save(ctx, in)
	})
}

func (d *Desktop) SetMCPServiceEnabled(ctx context.Context, name string, enabled bool) error {
	return d.mutate(ctx, func() error {
		if enabled && !d.app.r.extensions.Enabled(mcphub.ID) {
			return errors.New("请先启用 MCP 扩展")
		}
		return d.app.r.mcpGateway.SetEnabled(ctx, name, enabled)
	})
}

func (d *Desktop) DeleteMCPService(ctx context.Context, name string) error {
	return d.mutate(ctx, func() error { return d.app.r.mcpGateway.Delete(name) })
}
