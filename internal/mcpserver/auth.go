package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

type RoomContext struct {
	Room         string `json:"room"`
	RoomKind     string `json:"room_kind,omitempty"`
	Channel      string `json:"channel"`
	Scope        string `json:"scope"`
	Peer         string `json:"peer,omitempty"`
	PeerIdentity string `json:"peer_identity,omitempty"`
	PeerProfile  string `json:"peer_profile,omitempty"`
}

type RoomTokens struct {
	mu       sync.RWMutex
	byToken  map[string]RoomContext
	byDigest map[string]string
}

func NewRoomTokens() *RoomTokens {
	return &RoomTokens{
		byToken:  map[string]RoomContext{},
		byDigest: map[string]string{},
	}
}

func roomContextFromHeaders(headers map[string]string) RoomContext {
	return RoomContext{
		Room:         strings.TrimSpace(headers["X-Aicat-Room"]),
		RoomKind:     strings.TrimSpace(headers["X-Aicat-Room-Kind"]),
		Channel:      strings.TrimSpace(headers["X-Aicat-Channel"]),
		Scope:        strings.TrimSpace(headers["X-Aicat-Scope"]),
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
		Scope:        strings.TrimSpace(h.Get("X-Aicat-Scope")),
		Peer:         strings.TrimSpace(h.Get("X-Aicat-Peer")),
		PeerIdentity: strings.TrimSpace(h.Get("X-Aicat-Peer-Identity")),
		PeerProfile:  strings.TrimSpace(h.Get("X-Aicat-Peer-Profile")),
	}
}

func (rt *RoomTokens) Issue(headers map[string]string) string {
	ctx := roomContextFromHeaders(headers)
	rawKey, _ := json.Marshal(ctx)
	key := string(rawKey)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if existing, ok := rt.byDigest[key]; ok {
		return existing
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	token := hex.EncodeToString(b[:])
	rt.byToken[token] = ctx
	rt.byDigest[key] = token
	return token
}

func (rt *RoomTokens) Lookup(token string) (RoomContext, bool) {
	if rt == nil || token == "" {
		return RoomContext{}, false
	}
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	ctx, ok := rt.byToken[token]
	return ctx, ok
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
	r := authScopeFromContext(ctx).room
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
	if r.Scope != "" {
		h["X-Aicat-Scope"] = r.Scope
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
	if rc, ok := roomTokens.Lookup(tok); ok {
		return authScope{authorized: true, isRoom: true, room: rc}
	}
	return authScope{}
}
