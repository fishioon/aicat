package messages

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

type Channel struct {
	home, id string
	managed  bool
	mu       sync.Mutex
	sendMu   sync.Mutex
	imageMu  sync.Mutex
	state    State
	records  []Record

	proc                  *channelhost.Process
	httpSession           *httpSession
	httpLoginWake         chan struct{}
	changed, roomsChanged func()
	Account               config.Channel
	dispatcher            *Dispatcher
	rooms                 *roomStore
	runner                *agent.Runner
	inbox                 *Inbox
	manifest              *channelplugin.Manifest
}

func New(home string, account config.Channel, runner *agent.Runner, changed, roomsChanged func()) *Channel {
	rooms := newRoomStore(home, account.ID)
	c := &Channel{home: home, id: account.ID, Account: account, managed: account.Endpoint == "", runner: runner,
		changed: changed, roomsChanged: roomsChanged, rooms: rooms, inbox: &Inbox{rooms: rooms}, state: State{Phase: "stopped", Username: account.Username, Endpoint: account.Endpoint}}
	if account.Username == "" {
		return c
	}
	if db, err := openRoomDB(home); err == nil {
		c.state.AccountID, _ = db.accountID(account)
	}
	raw, _ := os.ReadFile(c.httpIconPath())
	c.state.Icon = string(raw)
	return c
}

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
		c.changed()
	}
}

func (c *Channel) Receive(ctx context.Context, msg Message) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	username := c.Account.Username
	records, err := c.receiveMessages(username, []Message{msg}, "")
	if err != nil {
		return Record{}, err
	}
	c.roomsChanged()
	return records[0], nil
}

func (c *Channel) receiveMessages(username string, msgs []Message, batch string) ([]Record, error) {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	if d != nil && d.username != username {
		return nil, errors.New("渠道账号已变化，请重新启用")
	}
	records, err := c.inbox.receiveAndDispatch(username, msgs, d, batch)
	if err != nil {
		return nil, err
	}
	c.remember(d, records...)
	return records, nil
}

func (c *Channel) remember(d *Dispatcher, records ...Record) {
	const limit = 50
	c.mu.Lock()
	defer c.mu.Unlock()
	if d == nil || d != c.dispatcher {
		return
	}
	c.records = append(c.records, records[max(0, len(records)-limit):]...)
	c.records = c.records[max(0, len(c.records)-limit):]
}

func (c *Channel) RecentMessages() []Record {
	c.mu.Lock()
	records := append([]Record{}, c.records...)
	c.mu.Unlock()
	inbound := make(map[string]*Record)
	for i := range records {
		if !records[i].Outbound {
			inbound[records[i].ID] = &records[i]
		}
	}
	for _, t := range c.rooms.tasks.list(c.Account.Username) {
		if record := inbound[t.ID]; record != nil {
			record.TaskStatus, record.Error = t.Status, t.Error
		}
	}
	return records
}

func (c *Channel) ReadRoom(ctx context.Context, room string) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	username := c.Account.Username
	return c.inbox.Room(username, room)
}
