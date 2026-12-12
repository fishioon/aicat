//go:build !nogui && e2e

package app

import (
	"context"

	"github.com/fishioon/aicat/internal/channelplugin"
)

// The preview fixtures use a local registry with pinned package descriptors.
func (d *Desktop) InstallChannelPackage(ctx context.Context, descriptor channelplugin.Descriptor) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return d.app.r.extensions.InstallChannelPackage(ctx, descriptor)
}
