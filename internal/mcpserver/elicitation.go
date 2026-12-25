package mcpserver

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/messages"
)

// Resolve the destination from the current Room token on every call. Neither
// admin-supplied forwarding headers nor an upstream tool can choose a recipient.
func PrivatePresenter(rooms interface {
	SendRoomMessage(context.Context, string, string) (messages.Receipt, error)
}) func(context.Context) func(string) error {
	return func(ctx context.Context) func(string) error {
		scope := authScopeFromContext(ctx)
		r := scope.room
		if !scope.authorized || !scope.isRoom || r.RoomKind != "direct" || r.Room == "" ||
			r.Peer == "" || r.AccountID == "" || r.Peer == r.AccountID {
			return nil
		}
		return func(text string) error {
			receipt, err := rooms.SendRoomMessage(ctx, r.Room, text)
			if err != nil || receipt.Status != "sent" {
				return errors.New("未确认授权提示送达，请先核对当前私聊，勿自动重发")
			}
			return nil
		}
	}
}
