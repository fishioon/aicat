package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/certificate"
	capture "github.com/fishioon/aicat/internal/gateway/addons/traffic"
	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/gorilla/websocket"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

func TestAgentProxies(t *testing.T) {
	// SetFallbackRoots is process-wide. Only the test proxy trusts the fixture CA.
	if os.Getenv("AICAT_PROXY_FIXTURE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAgentProxies$", "-test.timeout=25s")
		cmd.Env = append(os.Environ(), "AICAT_PROXY_FIXTURE=1", "GODEBUG=x509usefallbackroots=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	upstream, err := certificate.Open(t.TempDir())
	must(err)
	roots := x509.NewCertPool()
	roots.AddCert(upstream.GetRootCA())
	x509.SetFallbackRoots(roots)
	cert, err := upstream.GetCert("localhost")
	must(err)
	fixture := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy identity sent to upstream")
		}
		switch r.URL.Path {
		case "/login":
			io.WriteString(w, "secret-login")
		case "/v2/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `data: {"usage":{"prompt_tokens":5,"completion_tokens":1}}

data: {"type":"error","error":{"message":"secret-detail"}}

`)
		case "/v1/messages":
			if r.Header.Get("Authorization") != "Bearer secret-token" {
				t.Error("missing native credential")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11,\"cache_read_input_tokens\":2}}}\n\n")
			w.(http.Flusher).Flush()
			io.WriteString(w, "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":8}}\n\n")
		case "/backend-api/codex/responses":
			u := websocket.Upgrader{}
			ws, e := u.Upgrade(w, r, nil)
			if e != nil {
				t.Error(e)
				return
			}
			defer ws.Close()
			for i := 0; i < 3; i++ {
				if _, _, e = ws.ReadMessage(); e != nil {
					t.Error(e)
					return
				}
				if i == 2 {
					return
				}
				for _, frame := range []string{
					fmt.Sprintf(`{"type":"response.created","response":{"id":"r%d"}}`, i),
					`{"type":"response.output_text.delta","delta":"secret-content"}`,
					fmt.Sprintf(`{"type":"response.completed","response":{"id":"r%d","usage":{"input_tokens":9,"input_tokens_details":{"cached_tokens":4},"output_tokens":3}}}`, i),
					fmt.Sprintf(`{"type":"response.completed","response":{"id":"r%d"}}`, i),
				} {
					if e = ws.WriteMessage(websocket.TextMessage, []byte(frame)); e != nil {
						t.Error(e)
						return
					}
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	fixture.TLS = &tls.Config{Certificates: []tls.Certificate{*cert}}
	fixture.StartTLS()
	defer fixture.Close()
	base := strings.Replace(fixture.URL, "127.0.0.1", "localhost", 1)
	home := t.TempDir()
	calls, err := usage.Open(home)
	must(err)
	defer calls.Close()
	ca, err := certificate.Open(t.TempDir())
	must(err)
	svc, err := traffic.New(traffic.Options{})
	must(err)
	defer svc.Close()
	captureAddon := capture.New(svc.Recorder())
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	addr := ln.Addr().String()
	must(ln.Close())
	agents := &AgentProxy{CA: ca, GatewayAddr: addr, Calls: calls, Recorder: svc.Recorder(), Recording: captureAddon.Recording}

	gw, err := New(Options{Addr: addr, CA: ca, BufferedBodyLimit: 1 << 20, Agents: agents, Addons: []proxy.Addon{captureAddon},
		ShouldIntercept: func(r *http.Request) bool {
			return strings.HasPrefix(r.Host, "localhost:") && requestmeta.Agent(r) != ""
		}})
	must(err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- gw.Run(ctx) }()
	select {
	case <-gw.Ready():
	case err := <-done:
		t.Fatal(err)
	}
	endpoint := func(agent string) *url.URL {
		env := agents.Environment(agent)
		values := map[string]string{}
		for _, pair := range env {
			k, v, _ := strings.Cut(pair, "=")
			values[k] = v
		}
		if values["NODE_EXTRA_CA_CERTS"] != ca.PublicPath() || values["CODEX_CA_CERTIFICATE"] != ca.PublicPath() || values["HTTPS_PROXY"] != values["http_proxy"] || !strings.Contains(values["NO_PROXY"], "127.0.0.1") {
			t.Fatal(env)
		}
		u, e := url.Parse(values["HTTPS_PROXY"])
		must(e)
		return u
	}
	httpProxy, wsProxy := endpoint("claude"), endpoint("codex")
	if httpProxy.Host != addr || wsProxy.Host != addr || httpProxy.User.String() == wsProxy.User.String() || wsProxy.String() != endpoint("codex").String() {
		t.Fatal("proxy identity")
	}
	// A matching hostname, agent-like user agent, or forged label cannot
	// opt external traffic into the managed tunnel or its statistics.
	for _, user := range []*url.Userinfo{nil, url.UserPassword("aicat", "codex"), wsProxy.User} {
		r := &http.Request{Method: "CONNECT", Host: "chatgpt.com:443", RemoteAddr: "127.0.0.1:44321", Header: http.Header{"User-Agent": {"Codex"}}}
		if user != nil {
			r.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user.String())))
		}
		agents.identify(r)
		if agents.intercept(r) != (user == wsProxy.User) || r.Header.Get("Proxy-Authorization") != "" {
			t.Fatal("unexpected TLS policy")
		}
		r.Host = "other.example:443"
		if agents.intercept(r) {
			t.Fatal("unexpected host")
		}
	}
	// Verify passthrough with a client trusting only the original upstream CA.
	captureAddon.SetRecording(false)
	external := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: addr}), TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 5 * time.Second}
	res, err := external.Post(base+"/v2/chat/completions", "application/json", strings.NewReader("{}"))
	must(err)
	_, err = io.Copy(io.Discard, res.Body)
	must(err)
	res.Body.Close()
	external.CloseIdleConnections()
	captureAddon.SetRecording(true)
	pool := x509.NewCertPool()
	pool.AddCert(ca.GetRootCA())
	clientTLS := &tls.Config{RootCAs: pool}
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(httpProxy), TLSClientConfig: clientTLS}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	for _, path := range []string{"/v2/chat/completions", "/login", "/v1/messages"} {
		captureAddon.SetRecording(path != "/v2/chat/completions")
		req, e := http.NewRequest("POST", base+path+"?secret-query", strings.NewReader(`{"model":"fixture","messages":["secret-prompt"]}`))
		must(e)
		req.Header.Set("Authorization", "Bearer secret-token")
		res, e := client.Do(req)
		must(e)
		b, e := io.ReadAll(res.Body)
		res.Body.Close()
		must(e)
		if res.StatusCode != 200 || path == "/v1/messages" && !bytes.Contains(b, []byte("message_delta")) {
			t.Fatalf("response %s %s", res.Status, b)
		}
	}
	// Same path, model and User-Agent on concurrent tunnels, one still reused.
	second := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(wsProxy), TLSClientConfig: clientTLS}, Timeout: 5 * time.Second}
	defer second.CloseIdleConnections()
	var requests sync.WaitGroup
	for _, c := range []*http.Client{&client, &second} {
		requests.Go(func() {
			req, err := http.NewRequest("POST", base+"/v1/messages", strings.NewReader(`{"model":"fixture"}`))
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Authorization", "Bearer secret-token")
			req.Header.Set("User-Agent", "generic-sdk")
			res, err := c.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			if _, err = io.Copy(io.Discard, res.Body); err != nil {
				t.Error(err)
			}
		})
	}
	requests.Wait()
	dialer := websocket.Dialer{Proxy: http.ProxyURL(wsProxy), TLSClientConfig: clientTLS, HandshakeTimeout: 5 * time.Second}
	ws, _, err := dialer.Dial("wss"+strings.TrimPrefix(base, "https")+"/backend-api/codex/responses", nil)
	must(err)
	defer ws.Close()
	for i := 0; i < 3; i++ {
		must(ws.WriteJSON(map[string]string{"type": "response.create", "model": "fixture"}))
		if i < 2 {
			for range 4 {
				_, _, err = ws.ReadMessage()
				must(err)
			}
		}
	}
	_, _, err = ws.ReadMessage()
	if err == nil {
		t.Fatal("expected disconnected stream")
	}
	var page traffic.Page
	for deadline := time.Now().Add(3 * time.Second); ; {
		page, err = svc.List(t.Context(), traffic.Query{})
		must(err)
		done := 0
		for _, v := range page.Items {
			if v.State == traffic.Completed || v.State == traffic.Failed {
				done++
			}
		}
		if done == 6 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	must(<-done)
	captureAddon.Wait()
	raw, err := os.ReadFile(filepath.Join(home, "state", "usage.jsonl"))
	must(err)
	if len(page.Items) != 6 || bytes.Count(raw, []byte("\n")) != 7 || bytes.Contains(raw, []byte("secret-")) {
		t.Fatalf("records %d / usage %s", len(page.Items), raw)
	}
	for _, item := range page.Items {
		rec, e := svc.Get(t.Context(), item.ID)
		must(e)
		b, e := json.Marshal(rec)
		must(e)
		if bytes.Contains(b, []byte("secret-")) {
			t.Fatal("captured credentials or prompt")
		}
	}
	report, err := calls.Summary("7d", time.Now())
	must(err)
	if report.Total.Requests != 7 || report.Total.Failures != 2 || report.Total.Input != 48 || report.Total.Output != 31 || report.Total.CacheRead != 14 || len(report.Agents) != 2 {
		t.Fatalf("summary %+v", report)
	}
	messages := map[string]int{}
	var responses, failed int
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var r usage.Record
		must(json.Unmarshal(line, &r))
		switch {
		case r.API == "chat" && r.Failed() && r.Status == 200 && r.Input == 5 && r.Output == 1:
			// The upstream reported an error event while recording was off.
		case r.API == "anthropic" && r.Input == 11 && r.CacheRead == 2 && r.Output == 8:
			messages[r.Agent]++
		case r.Agent == "codex" && r.Failed():
			failed++
		case r.Agent == "codex" && r.API == "responses" && r.Input == 5 && r.Output == 3 && r.CacheRead == 4 && r.TTFTMs > 0:
			responses++
		default:
			t.Fatalf("unexpected usage %+v", r)
		}
	}
	if messages["claude"] != 2 || messages["codex"] != 1 || responses != 2 || failed != 1 {
		t.Fatal(string(raw))
	}
}
