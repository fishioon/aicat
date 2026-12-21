package extension

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
)

type HTTPRegistration struct {
	ID        string             `json:"id"`
	Existing  bool               `json:"existing,omitempty"`
	AccountID string             `json:"accountId,omitempty"`
	Login     *messages.Progress `json:"login,omitempty"`
}

func (h *Host) checkUniqueAccount(selfID, channelID, username string) error {
	for _, it := range h.registered() {
		if it.channel == nil || it.ID == selfID {
			continue
		}
		b, err := it.channel.HTTPBinding()
		if err != nil || b.ChannelID == "" {
			continue
		}
		if b.ChannelID == channelID && b.Username == username {
			return fmt.Errorf("该账号已绑定渠道 %s，请勿重复接入", it.ID)
		}
	}
	return nil
}

func (h *Host) RegisterHTTPChannel(ctx context.Context, id, name, endpoint, username, password string) (HTTPRegistration, error) {
	var result HTTPRegistration
	name = strings.TrimSpace(name)
	endpoint = strings.TrimSpace(endpoint)
	username = strings.TrimSpace(username)
	password = strings.TrimSpace(password)
	if id != "" {
		it := h.find(id)
		if it == nil || it.PackageFormat != "http" {
			return result, errors.New("没有这个 HTTP 消息渠道")
		}
		old, err := it.channel.HTTPBinding()
		if err != nil {
			return result, err
		}
		if username == "" {
			username = old.Username
		}
		if username != old.Username {
			return result, errors.New("不能修改已有渠道的 username，切换账号请单独添加")
		}
		if endpoint == old.Endpoint && password == "" {
			if !it.mu.TryLock() {
				return result, errors.New("扩展正在执行其他操作")
			}
			defer it.mu.Unlock()
			if err := config.SaveHTTPChannel(h.home, config.HTTPChannel{ID: id, Name: name}); err != nil {
				return result, err
			}
			h.itemsMu.Lock()
			it.Name = name
			h.itemsMu.Unlock()
			h.notifyChange()
			return HTTPRegistration{ID: id}, nil
		}
		if it.on.Load() {
			return result, errors.New("请先停用扩展再修改账号")
		}
		if password == "" {
			password = old.Password
		}
	}
	if username == "" {
		return result, errors.New("请填写渠道 username")
	}
	conn, err := messages.ConnectHTTP(ctx, endpoint, username, password)
	if err != nil || conn.Login != nil {
		return HTTPRegistration{Login: conn.Login}, err
	}
	h.packageMu.Lock()
	defer h.packageMu.Unlock()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	cfg, err := config.Load(h.home)
	if err != nil {
		return result, err
	}
	target, existing, err := h.httpTarget(cfg, &conn, id)
	if err != nil {
		return result, err
	}
	result.ID = target
	if existing {
		result.Existing = true
		return result, nil
	}
	old := h.find(target)
	if old != nil {
		if !old.mu.TryLock() {
			return result, errors.New("扩展正在执行其他操作")
		}
		defer old.mu.Unlock()
		if old.PackageFormat == "http" {
			b, err := old.channel.HTTPBinding()
			if err != nil {
				return result, err
			}
			if b.AccountID != "" && b.AccountID != conn.AccountID {
				return result, errors.New("消息服务或账号已变化，请单独添加新账号")
			}
		}
	}
	ch := config.HTTPChannel{ID: target, Name: name}
	it := h.newHTTPItem(ch)
	active := cfg.Extensions[target].Enabled
	if old != nil {
		active = old.on.Swap(false)
		if active {
			old.stop()
		}
	}
	if err := it.channel.RegisterHTTP(ch, conn); err != nil {
		if active && old != nil {
			h.startChannel(old)
		}
		return result, err
	}
	h.itemsMu.Lock()
	if old == nil {
		h.items = append(h.items, it)
	} else {
		for i, item := range h.items {
			if item == old {
				h.items[i] = it
				break
			}
		}
	}
	if active {
		h.startChannel(it)
	}
	h.itemsMu.Unlock()
	h.notifyChange()
	h.notifyRooms()
	return result, nil
}

func (h *Host) startChannel(it *Item) {
	it.on.Store(true)
	it.start(h.ctx, func(ctx context.Context) { it.channel.Run(ctx, nil) })
}

func (h *Host) httpTarget(cfg config.Config, conn *messages.HTTPHandshake, edit string) (string, bool, error) {
	for _, it := range h.registered() {
		if it.channel == nil {
			continue
		}
		b, err := it.channel.HTTPBinding()
		if err != nil || b.ChannelID == "" {
			continue
		}
		if b.ChannelID == conn.ChannelID && b.Username == conn.Username {
			if edit != "" && edit != it.ID {
				return "", false, errors.New("账号已绑定其他渠道")
			}
			conn.Source = b.Source
			if edit == "" {
				return it.ID, true, nil
			}
			return it.ID, false, nil
		}
	}
	if edit != "" {
		return "", false, errors.New("消息服务或账号已变化，请单独添加新账号")
	}
	for n := 1; ; n++ {
		id := conn.ChannelID
		if n > 1 {
			id = fmt.Sprintf("%s-%d", conn.ChannelID, n)
		}
		if h.find(id) == nil && !cfg.Extensions[id].Enabled {
			return id, false, nil
		}
	}
}
