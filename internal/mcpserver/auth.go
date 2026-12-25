package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
)

type RoomContext struct {
	Room         string `json:"room"`
	RoomKind     string `json:"room_kind,omitempty"`
	Channel      string `json:"channel"`
	Username     string `json:"username,omitempty"`
	AccountID    string `json:"account_id"`
	Peer         string `json:"peer,omitempty"`
	PeerIdentity string `json:"peer_identity,omitempty"`
	PeerProfile  string `json:"peer_profile,omitempty"`
}

type roomAuthEntry struct {
	token string
	ctx   RoomContext
}

type RoomTokens struct {
	mu     sync.RWMutex
	byRoom map[string]roomAuthEntry
}

func NewRoomTokens() *RoomTokens {
	return &RoomTokens{
		byRoom: map[string]roomAuthEntry{},
	}
}

func roomContextFromHeaders(headers map[string]string) RoomContext {
	return RoomContext{
		Room:         strings.TrimSpace(headers["X-Aicat-Room"]),
		RoomKind:     strings.TrimSpace(headers["X-Aicat-Room-Kind"]),
		Channel:      strings.TrimSpace(headers["X-Aicat-Channel"]),
		Username:     strings.TrimSpace(headers["X-Aicat-Username"]),
		AccountID:    strings.TrimSpace(headers["X-Aicat-Account-Id"]),
		Peer:         strings.TrimSpace(headers["X-Aicat-Peer"]),
		PeerIdentity: strings.TrimSpace(headers["X-Aicat-Peer-Identity"]),
		PeerProfile:  strings.TrimSpace(headers["X-Aicat-Peer-Profile"]),
	}
}

func roomContextFromHTTPHeader(h http.Header) RoomContext {
	if h == nil {
		return RoomContext{}
	}
	return RoomContext{
		Room:         strings.TrimSpace(h.Get("X-Aicat-Room")),
		RoomKind:     strings.TrimSpace(h.Get("X-Aicat-Room-Kind")),
		Channel:      strings.TrimSpace(h.Get("X-Aicat-Channel")),
		Username:     strings.TrimSpace(h.Get("X-Aicat-Username")),
		AccountID:    strings.TrimSpace(h.Get("X-Aicat-Account-Id")),
		Peer:         strings.TrimSpace(h.Get("X-Aicat-Peer")),
		PeerIdentity: strings.TrimSpace(h.Get("X-Aicat-Peer-Identity")),
		PeerProfile:  strings.TrimSpace(h.Get("X-Aicat-Peer-Profile")),
	}
}

func randomHexToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func (rt *RoomTokens) Issue(headers map[string]string) string {
	ctx := roomContextFromHeaders(headers)
	if ctx.Room == "" {
		return ""
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if existing, ok := rt.byRoom[ctx.Room]; ok {
		sameCaller := existing.ctx.Channel == ctx.Channel &&
			existing.ctx.AccountID == ctx.AccountID &&
			existing.ctx.Peer == ctx.Peer &&
			existing.ctx.PeerIdentity == ctx.PeerIdentity
		if sameCaller {
			existing.ctx = ctx
			rt.byRoom[ctx.Room] = existing
			return existing.token
		}
	}
	token := randomHexToken()
	rt.byRoom[ctx.Room] = roomAuthEntry{token: token, ctx: ctx}
	return token
}

func (rt *RoomTokens) Verify(roomID, token string) (RoomContext, bool) {
	if rt == nil || roomID == "" || token == "" {
		return RoomContext{}, false
	}
	rt.mu.RLock()
	entry, ok := rt.byRoom[roomID]
	rt.mu.RUnlock()
	if !ok || subtle.ConstantTimeCompare([]byte(entry.token), []byte(token)) != 1 {
		return RoomContext{}, false
	}
	return entry.ctx, true
}

type authScopeKey struct{}

type authScope struct {
	authorized bool
	isRoom     bool
	room       RoomContext
}

func withAuthScope(ctx context.Context, scope authScope) context.Context {
	return context.WithValue(ctx, authScopeKey{}, scope)
}

func authScopeFromContext(ctx context.Context) authScope {
	scope, _ := ctx.Value(authScopeKey{}).(authScope)
	return scope
}

func RoomHeadersFromContext(ctx context.Context) map[string]string {
	return authScopeFromContext(ctx).room.headers()
}

func (rt *RoomTokens) ProxyHeaders(room, token string) map[string]string {
	r, ok := rt.Verify(room, token)
	if !ok || r.RoomKind != "direct" || r.Channel == "" || r.AccountID == "" || r.Peer == "" {
		return nil
	}
	return r.headers()
}

func (r RoomContext) headers() map[string]string {
	if r.Room == "" {
		return nil
	}
	h := map[string]string{"X-Aicat-Room": r.Room}
	if r.RoomKind != "" {
		h["X-Aicat-Room-Kind"] = r.RoomKind
	}
	if r.Channel != "" {
		h["X-Aicat-Channel"] = r.Channel
	}
	if r.Username != "" {
		h["X-Aicat-Username"] = r.Username
	}
	if r.AccountID != "" {
		h["X-Aicat-Account-Id"] = r.AccountID
	}
	if r.Peer != "" {
		h["X-Aicat-Peer"] = r.Peer
	}
	if r.PeerIdentity != "" {
		h["X-Aicat-Peer-Identity"] = r.PeerIdentity
	}
	if r.PeerProfile != "" {
		h["X-Aicat-Peer-Profile"] = r.PeerProfile
	}
	return h
}

func bearerToken(h http.Header) string {
	if h == nil {
		return ""
	}
	v := h.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(v, prefix) {
		return ""
	}
	return v[len(prefix):]
}

func resolveAuthScope(h http.Header, adminToken string, roomTokens *RoomTokens) authScope {
	tok := bearerToken(h)
	if tok == "" {
		return authScope{}
	}
	if adminToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(adminToken)) == 1 {
		return authScope{authorized: true, isRoom: false, room: roomContextFromHTTPHeader(h)}
	}
	roomID := ""
	if h != nil {
		roomID = strings.TrimSpace(h.Get("X-Aicat-Room"))
	}
	if rc, ok := roomTokens.Verify(roomID, tok); ok {
		return authScope{authorized: true, isRoom: true, room: rc}
	}
	return authScope{}
}
