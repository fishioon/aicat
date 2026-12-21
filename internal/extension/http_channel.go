package extension

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
)

type HTTPRegistration struct {
	ID           string                `json:"id"`
	Existing     bool                  `json:"existing,omitempty"`
	Confirmation string                `json:"confirmation,omitempty"`
	Previous     string                `json:"previous,omitempty"`
	AccountID    string                `json:"accountId,omitempty"`
	Login        *channelhost.Progress `json:"login,omitempty"`
}

func (h *Host) RegisterHTTPChannel(ctx context.Context, id, name, endpoint, token, confirmation string) (HTTPRegistration, error) {
	var result HTTPRegistration
	name, endpoint, token = strings.TrimSpace(name), strings.TrimSpace(endpoint), strings.TrimSpace(token)
	if id != "" {
		it := h.find(id)
		if it == nil || it.PackageFormat != "http" {
			return result, errors.New("没有这个 HTTP 消息渠道")
		}
		old, err := it.channel.HTTPBinding()
		if err != nil {
			return result, err
		}
		if endpoint == old.Endpoint && token == "" {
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
	}
	conn, err := messages.ConnectHTTP(ctx, endpoint, token)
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
	target, reuse, err := h.httpTarget(cfg, &conn, id)
	if err != nil {
		return result, err
	}
	result.ID = target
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
			if id == "" && b.Endpoint == conn.Endpoint && b.Service != "" {
				result.Existing = true
				return result, nil
			}
			result.Previous = b.Endpoint
			if id == "" && name == "" {
				name = old.Name
			}
		}
	}
	key := ""
	if reuse && (id == "" || result.Previous != conn.Endpoint) {
		identity := strings.Join([]string{target, conn.Service, conn.AccountID, conn.Source, result.Previous, conn.Endpoint}, "\x00")
		key = fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	}
	if confirmation != key {
		if confirmation != "" {
			return result, errors.New("渠道身份或地址已变化，请重新确认")
		}
		result.Confirmation = key
		result.AccountID = conn.AccountID
		return result, nil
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

// Existing bindings win over a newly allocated instance, even after a URL change.
func (h *Host) httpTarget(cfg config.Config, conn *messages.HTTPHandshake, edit string) (string, bool, error) {
	var legacy *Item
	var previous string
	for _, ch := range cfg.HTTPChannels {
		it := h.find(ch.ID)
		b, err := it.channel.HTTPBinding()
		if err != nil {
			return "", false, err
		}
		if b.Service == conn.Service && b.AccountID == conn.AccountID {
			if edit != "" && edit != ch.ID {
				return "", false, errors.New("账号已绑定其他渠道")
			}
			conn.Source = b.Source
			return ch.ID, true, nil
		}
		if b.Service == "" && (ch.ID == edit || edit == "" && b.Endpoint == conn.Endpoint) {
			legacy, previous = it, b.Endpoint
		}
	}
	if legacy != nil {
		source, err := legacy.channel.LegacyHTTPSource(previous, conn.AccountID)
		conn.Source = source
		return legacy.ID, true, err
	}
	if edit != "" {
		return "", false, errors.New("消息服务或账号已变化，请单独添加新账号")
	}
	for n := 1; ; n++ {
		id := conn.Service
		if n > 1 {
			id = fmt.Sprintf("%s-%d", conn.Service, n)
		}
		item := h.find(id)
		if item != nil {
			if n != 1 || item.PackageFormat != "aicat" {
				continue
			}
			account, source := item.channel.NativeIdentity(cfg.Extensions[id])
			if account != "" {
				if account != conn.AccountID {
					continue
				}
				conn.Source = source
				return id, true, nil
			}
		}
		source := messages.AccountSource(id, conn.AccountID)
		matched, used, err := messages.RoomSourceExists(h.home, id, source)
		if err != nil {
			return "", false, err
		}
		if matched {
			conn.Source = source
			return id, true, nil
		}
		if item == nil && !used && !cfg.Extensions[id].Enabled {
			return id, false, nil
		}
	}
}
