//go:build !nogui

package app

import (
	"context"

	"github.com/fishioon/aicat/internal/channelplugin"
)

func (d *Desktop) InstallExtensionSource(ctx context.Context, request channelplugin.SourceRequest) (string, error) {
	if !d.available() {
		return "", errNotReady
	}
	defer d.app.notifyState()
	return d.app.r.extensions.InstallSource(ctx, request)
}

func (d *Desktop) ParseExtensionSource(ctx context.Context, request channelplugin.SourceRequest) (channelplugin.Source, error) {
	return channelplugin.ParseSource(request.Source, request.Version)
}

func (d *Desktop) CancelExtensionSourceInstallation(ctx context.Context) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return d.app.r.extensions.CancelSourceInstallation()
}
