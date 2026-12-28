package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
)

// AgentProxy assigns opaque, process-local labels for accounting on the shared
// proxy. A label is never a model credential or a grant to any Room.
type AgentProxy struct {
	CA          *certificate.Authority
	GatewayAddr string
	Calls       *usage.Store
	Recorder    *traffic.Recorder
	Recording   func() bool

	mu        sync.Mutex
	endpoints map[string]string
	labels    map[string]string
}

func (a *AgentProxy) Environment(id string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.endpoints == nil {
		a.endpoints = make(map[string]string)
		a.labels = make(map[string]string)
	}
	endpoint := a.endpoints[id]
	if endpoint == "" {
		label := rand.Text()
		endpoint = (&url.URL{Scheme: "http", Host: a.GatewayAddr, User: url.UserPassword("aicat", label)}).String()
		a.endpoints[id] = endpoint
		a.labels[base64.StdEncoding.EncodeToString([]byte("aicat:"+label))] = id
	}
	bypass := "localhost,127.0.0.1,::1,ai.cat"
	if host := config.Host(a.GatewayAddr); host != "" && host != "127.0.0.1" && host != "::1" {
		bypass += "," + host
	}
	env := []string{"NODE_USE_ENV_PROXY=1"}
	for _, v := range []string{"HTTP_PROXY=" + endpoint, "HTTPS_PROXY=" + endpoint, "NO_PROXY=" + bypass} {
		key, value, _ := strings.Cut(v, "=")
		env = append(env, v, strings.ToLower(key)+"="+value)
	}
	if a.CA.Available() {
		env = append(env, "NODE_EXTRA_CA_CERTS="+a.CA.PublicPath(), "CODEX_CA_CERTIFICATE="+a.CA.PublicPath())
	}
	return env
}

// Consume the hop-by-hop header before any capture, TLS decision or forwarding.
// Missing or unrecognized labels retain the ordinary proxy's interception policy.
func (a *AgentProxy) identify(r *http.Request) {
	values := r.Header.Values("Proxy-Authorization")
	r.Header.Del("Proxy-Authorization")
	if len(values) != 1 {
		return
	}
	scheme, encoded, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "Basic") {
		return
	}
	a.mu.Lock()
	id := a.labels[encoded]
	a.mu.Unlock()
	if id == "" {
		return
	}
	if ip, _, err := listenaddr.Parse(r.RemoteAddr); err == nil && listenaddr.IsLocal(ip) {
		requestmeta.MarkAgent(r, id)
	}
}

func (a *AgentProxy) intercept(r *http.Request) bool {
	if requestmeta.Agent(r) == "" || !a.CA.Available() {
		return false
	}
	switch config.Host(r.Host) {
	case "chatgpt.com", "api.openai.com", "api.anthropic.com", "copilot.tencent.com", "api.codebuddy.cn", "api.deepseek.com":
		return true
	}
	return false
}
