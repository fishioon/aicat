package extension

import (
	"context"
	"errors"
	"strings"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
)

type HTTPRegistration struct {
	ID       string             `json:"id"`
	Existing bool               `json:"existing,omitempty"`
	Login    *messages.Progress `json:"login,omitempty"`
}

func (h *Host) accountItem(ch config.Channel) *Item {
	ext := Extension{ID: ch.ExtensionID(), ChannelID: ch.ID, Name: ch.Name, PackageSource: "http", PackageFormat: "http", Summary: "HTTP 消息源", Lede: "通过 AICat HTTP 消息接口接入远程或本地消息服务。", Categories: []string{"消息渠道"}}
	if ch.PluginID != "" {
		ext.PluginID = ch.PluginID
		ext.PackageFormat = "aicat"
		ext.PackageSource = "managed"
		ext.Name = ch.PluginID
	}
	return &Item{Extension: ext, channel: messages.New(h.home, ch, h.runner, h.notifyChange, h.notifyRooms)}
}

func (h *Host) saveAccount(edit string, ch config.Channel, save func(*messages.Channel, *messages.Channel) error) (HTTPRegistration, error) {
	h.packageMu.Lock()
	defer h.packageMu.Unlock()
	id := ch.ExtensionID()
	old := h.find(id)
	var previous *messages.Channel
	if edit != "" {
		prior := h.find(edit)
		if prior == nil || prior.channel == nil || prior.PluginID != ch.PluginID || prior.channel.Account.ID != ch.ID ||
			(edit != id && (prior.channel.Account.AccountID != "" || old != nil)) {
			return HTTPRegistration{}, errors.New("账号已变化，请单独添加新账号")
		}
		old = prior
	}
	if old != nil {
		if old.channel == nil || old.PluginID != ch.PluginID && old.on.Load() {
			return HTTPRegistration{}, errors.New("该平台账号已添加")
		}
		if edit == "" && old.PluginID == ch.PluginID {
			return HTTPRegistration{ID: id, Existing: true}, nil
		}
		previous = old.channel
		if !old.mu.TryLock() {
			return HTTPRegistration{}, errors.New("扩展正在执行其他操作")
		}
		defer old.mu.Unlock()
		if old.on.Load() {
			return HTTPRegistration{}, errors.New("请先停用扩展再修改账号")
		}
	}
	next := h.accountItem(ch)
	if err := save(next.channel, previous); err != nil {
		return HTTPRegistration{}, err
	}
	h.itemsMu.Lock()
	if old == nil {
		h.items = append(h.items, next)
	} else {
		for i, it := range h.items {
			if it == old {
				h.items[i] = next
				break
			}
		}
	}
	h.itemsMu.Unlock()
	h.notifyChange()
	h.notifyRooms()
	return HTTPRegistration{ID: id}, nil
}

func (h *Host) RegisterHTTPChannel(ctx context.Context, id, name, endpoint, username, password string) (HTTPRegistration, error) {
	name, endpoint, username = strings.TrimSpace(name), strings.TrimSpace(endpoint), strings.TrimSpace(username)
	if id != "" {
		it := h.find(id)
		if it == nil || it.channel == nil || it.channel.Account.ID == "" || it.PluginID != "" {
			return HTTPRegistration{}, errors.New("没有这个渠道账号")
		}
		old := it.channel.Account
		if username == old.Username && endpoint != "" && endpoint == old.Endpoint && password == "" {
			if !it.mu.TryLock() {
				return HTTPRegistration{}, errors.New("扩展正在执行其他操作")
			}
			defer it.mu.Unlock()
			if h.find(id) != it {
				return HTTPRegistration{}, errors.New("渠道已变化")
			}
			if err := config.UpdateExtension(h.home, id, map[string]any{"channel": map[string]any{"name": name}}); err != nil {
				return HTTPRegistration{}, err
			}
			h.itemsMu.Lock()
			it.Name = name
			h.itemsMu.Unlock()
			h.notifyChange()
			return HTTPRegistration{ID: id}, nil
		}
		if it.on.Load() {
			return HTTPRegistration{}, errors.New("请先停用扩展再修改账号")
		}
	}
	conn, err := messages.ConnectHTTP(ctx, endpoint, username, password)
	if err != nil || conn.Login != nil {
		return HTTPRegistration{Login: conn.Login}, err
	}
	if err = ctx.Err(); err != nil {
		return HTTPRegistration{}, err
	}
	ch := config.Channel{ID: conn.ChannelID, AccountID: conn.AccountID, Username: username, Endpoint: conn.Endpoint, Name: name}
	return h.saveAccount(id, ch, func(c, _ *messages.Channel) error { return c.RegisterHTTP(conn, password) })
}

func (h *Host) ConfigureMessageChannel(ctx context.Context, id string, account messages.AccountConfig) (HTTPRegistration, error) {
	it := h.find(id)
	if it == nil || it.channel == nil || it.PluginID == "" {
		return HTTPRegistration{}, errors.New("没有这个消息渠道")
	}
	ch := it.channel.Account
	m, err := h.plugins.Manifest(ch.PluginID)
	if err != nil {
		return HTTPRegistration{}, err
	}
	edit := ""
	var previous *messages.Channel
	if ch.ID != "" {
		if it.on.Load() {
			return HTTPRegistration{}, errors.New("请先停用扩展再修改账号")
		}
		edit, previous = id, it.channel
	}
	ch.ID = m.ChannelID
	if supplied, ok := account.Values["username"].(string); ok {
		ch.Username = strings.TrimSpace(supplied)
	}
	needsUsername := m.NeedsUsername()
	if needsUsername && !config.ValidUsername(ch.Username) {
		return HTTPRegistration{}, errors.New("请填写有效的渠道 username")
	}
	if !needsUsername {
		ch.Username = ""
	}
	probe := messages.New(h.home, ch, nil, nil, nil)
	settings, login, err := probe.PrepareManaged(ctx, m, account.Values, previous)
	if err != nil || login != nil {
		return HTTPRegistration{Login: login}, err
	}
	if err = ctx.Err(); err != nil {
		return HTTPRegistration{}, err
	}
	return h.saveAccount(edit, probe.Account, func(c, old *messages.Channel) error {
		if previous != old && edit != "" {
			return errors.New("渠道已变化")
		}
		return c.SaveManaged(m, settings, previous)
	})
}
