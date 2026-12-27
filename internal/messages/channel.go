package messages

import (
	"context"
	"log/slog"
	"sync"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

type Channel struct {
	home, id  string
	managed   bool
	mu        sync.Mutex
	sendMu    sync.Mutex
	mediaMu   sync.Mutex
	ingressMu sync.Mutex
	state     State

	proc                  *channelhost.Process
	httpSession           *httpSession
	httpLoginWake         chan struct{}
	changed, roomsChanged func()
	Account               config.Channel
	dispatcher            *Dispatcher
	rooms                 *roomStore
	runner                *agent.Runner
	manifest              *channelplugin.Manifest
}

func New(home string, account config.Channel, runner *agent.Runner, changed, roomsChanged func()) *Channel {
	rooms := newRoomStore(home, account.ID)
	c := &Channel{
		home: home, id: account.ID, Account: account, managed: account.PluginID != "", runner: runner,
		changed: changed, roomsChanged: roomsChanged, rooms: rooms,
		state: State{Phase: "stopped", AccountID: account.AccountID, Username: account.Username, Endpoint: account.Endpoint},
	}
	if account.ID == "" {
		return c
	}
	if db, err := openRoomDB(home); err == nil && account.AccountID != "" {
		_ = db.sql.QueryRow("SELECT icon FROM channel_accounts WHERE channel_id=? AND account_id=?", c.id, c.state.AccountID).Scan(&c.state.Icon)
	}
	return c
}

func (c *Channel) AccountID() string { c.mu.Lock(); defer c.mu.Unlock(); return c.state.AccountID }

func (c *Channel) connectedLocked() bool {
	return c.httpSession != nil && c.state.Phase == "connected"
}

func (c *Channel) status(phase, err string) {
	c.reportStatus(phase, err, nil)
}

func (c *Channel) reportStatus(phase, err string, progress *Progress) {
	c.mu.Lock()
	manifest := c.manifest
	c.state.Phase, c.state.Error, c.state.Progress = phase, err, progress
	dispatcher := c.dispatcher
	c.mu.Unlock()
	if err != "" {
		code := "CHANNEL_ERROR"
		if manifest != nil {
			for _, msgs := range manifest.StatusMessages {
				if _, known := msgs[err]; known {
					code = err
					break
				}
			}
		}
		slog.Error("message channel status", "channel", c.id, "phase", phase, "code", code)
	} else {
		slog.Info("message channel status", "channel", c.id, "phase", phase)
	}
	if phase == "connected" && dispatcher != nil {
		dispatcher.Signal()
	}
	c.changed()
}

func (c *Channel) Run(ctx context.Context, first func(activate func() error) error) error {
	return c.runHTTP(ctx, first)
}

func (c *Channel) reportStorageError(err error) {
	const message = "Room 消息保存失败，等待重试"
	c.mu.Lock()
	previous := c.state.Error
	if err != nil {
		c.state.Error = message
	} else if previous == message {
		c.state.Error = ""
	}
	changed := previous != c.state.Error
	c.mu.Unlock()
	if changed {
		if err != nil {
			slog.Error("room storage failed", "channel", c.id, "error", err)
		}
		c.changed()
	}
}
