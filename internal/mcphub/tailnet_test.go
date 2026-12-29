package mcphub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/gateway"
	"github.com/fishioon/aicat/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"golang.org/x/crypto/ssh"
	"tailscale.com/derp/derpserver"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
)

func testNetwork(t *testing.T) *testcontrol.Server {
	t.Helper()
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })
	for _, name := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE", "TS_CONTROL_URL", "TSNET_FORCE_LOGIN"} {
		t.Setenv(name, "")
	}
	relay := derpserver.New(key.NewNode(), logger.Discard)
	t.Cleanup(func() { relay.Close() })
	local := httptest.NewTLSServer(derpserver.Handler(relay))
	t.Cleanup(local.Close)
	region := &tailcfg.DERPRegion{RegionID: 1, RegionCode: "test", Nodes: []*tailcfg.DERPNode{{Name: "test", RegionID: 1, IPv4: "127.0.0.1", IPv6: "none", HostName: "127.0.0.1", DERPPort: local.Listener.Addr().(*net.TCPAddr).Port, InsecureForTests: true, STUNPort: -1}}}
	control := &testcontrol.Server{AllOnline: true, DERPMap: &tailcfg.DERPMap{Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{1: region}}, MagicDNSDomain: "lab.test", Logf: logger.Discard}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	return control
}

// Fixture returns only the source IP. No system command is run by the server.
func serveSSH(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(12 * time.Second))
	conn, channels, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	for ch := range channels {
		stream, requests, err := ch.Accept()
		if err != nil {
			return
		}
		for req := range requests {
			var q struct{ Command string }
			if req.Type != "exec" || ssh.Unmarshal(req.Payload, &q) != nil {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			switch q.Command {
			case "show-lab-id":
				fmt.Fprintln(stream, host)
			default:
				stream.Close()
				return
			}
			stream.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			stream.Close()
			break
		}
	}
}

func TestNoTailnetRoute(t *testing.T) {
	g := New(t.TempDir())
	dir, domains, err := g.SSHConfig("127.0.0.1:8888", "room", "token")
	if err != nil || dir != "" || len(domains) != 0 {
		t.Fatalf("unexpected SSH setup %q %v %v", dir, domains, err)
	}
	for _, path := range []string{g.sshRoot, filepath.Join(g.home, "credentials", "tailnet")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected state at %s", path)
		}
	}
}

func TestTailnetReenrollment(t *testing.T) {
	for _, state := range []string{"Starting", "NeedsLogin", "NeedsMachineAuth", "Stopped"} {
		if needsLogin(&ipnstate.Status{BackendState: state}) {
			t.Fatalf("unexpected enrollment in %s", state)
		}
	}
	if !needsLogin(&ipnstate.Status{BackendState: "NeedsLogin", AuthURL: "https://login.example.org"}) ||
		!needsLogin(&ipnstate.Status{Self: &ipnstate.PeerStatus{Expired: true}}) {
		t.Fatal("reauthentication required")
	}
}

func TestTailnetSSH(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("system OpenSSH and bash")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var issued atomic.Int32
	route := &TailnetRoute{ControlURL: "https://control.example.org", Domains: []string{"*.lab.test"}}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Extensions: map[string]any{tailnetExtension: route}}})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			w.WriteHeader(401)
			return
		}
		peer := r.Header.Get("X-Aicat-Peer")
		if peer == "" {
			handler.ServeHTTP(w, r)
			return
		}
		var req struct {
			ID     any
			Method string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Method != enrollMethod || r.Header.Get("Proxy-Authorization") != "" {
			w.WriteHeader(403)
			return
		}
		owner := map[string]string{"alice": "2", "bob": "3"}[peer]
		issued.Add(1)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]string{"owner": owner, "hostname": "client-" + peer, "authKey": "lab-secret"}})
	}))
	defer upstream.Close()
	old := http.DefaultTransport
	http.DefaultTransport = upstream.Client().Transport
	defer func() { http.DefaultTransport = old }()
	control := testNetwork(t)
	target := &tsnet.Server{Dir: t.TempDir(), ControlURL: control.HTTPTestServer.URL, AuthKey: "lab-secret", Hostname: "target", Logf: logger.Discard, UserLogf: logger.Discard}
	defer target.Close()
	st, err := target.Up(ctx)
	check(err)
	ln, err := target.Listen("tcp", ":22")
	check(err)
	defer ln.Close()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	signer, err := ssh.NewSignerFromKey(priv)
	check(err)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	var active atomic.Pointer[ssh.ServerConfig]
	active.Store(cfg)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(c, active.Load())
		}
	}()
	n := control.Node(st.Self.PublicKey)
	hi := n.Hostinfo.AsStruct()
	hi.SSH_HostKeys = []string{string(ssh.MarshalAuthorizedKey(signer.PublicKey()))}
	n.Hostinfo = hi.View()
	control.UpdateNode(n)
	g := New(filepath.Join(t.TempDir(), "space here"))
	g.Attach(mcp.NewServer(&mcp.Implementation{Name: "host", Version: "1"}, nil))
	g.Start(ctx)
	defer g.Stop()
	in := MCPServiceInput{Name: "lab", URL: upstream.URL, Enabled: true, Token: "private"}
	probe, err := g.Probe(ctx, in)
	check(err)
	if probe.Tailnet == nil {
		t.Fatal("missing route")
	}
	in.Tailnet = &TailnetRoute{ControlURL: route.ControlURL, Domains: []string{"*.different.test"}}
	if g.Save(ctx, in) == nil {
		t.Fatal("accepted altered domains")
	}
	in.Tailnet = probe.Tailnet
	check(g.Save(ctx, in))
	g.mu.Lock()
	g.published["lab"].network.control = control.HTTPTestServer.URL
	g.mu.Unlock()
	conflict := in
	conflict.Name = "second"
	if g.Save(ctx, conflict) == nil {
		t.Fatal("accepted conflicting route")
	}
	rt := mcpserver.NewRoomTokens()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	addr := listener.Addr().String()
	listener.Close()
	ca, err := certificate.Open(t.TempDir())
	check(err)
	gw, err := gateway.New(gateway.Options{Addr: addr, CA: ca, BufferedBodyLimit: 1024, HandleConnect: g.HandleConnect(rt.ProxyHeaders)})
	check(err)
	done := make(chan error, 1)
	go func() { done <- gw.Run(ctx) }()
	select {
	case <-gw.Ready():
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() { cancel(); <-done }()
	issue := func(peer, kind string) string {
		return rt.Issue(map[string]string{"X-Aicat-Room": peer, "X-Aicat-Room-Kind": kind, "X-Aicat-Peer": peer, "X-Aicat-Channel": "test", "X-Aicat-Account-Id": "bot"})
	}
	a, b := issue("alice", "direct"), issue("bob", "direct")
	if rt.ProxyHeaders("alice", b) != nil || rt.ProxyHeaders("chat", issue("chat", "group")) != nil {
		t.Fatal("forged identity accepted")
	}
	dirs := map[string]string{}
	for peer, token := range map[string]string{"alice": a, "bob": b} {
		dir, domains, err := g.SSHConfig(addr, peer, token)
		check(err)
		if len(domains) != 1 || domains[0] != "*.lab.test" {
			t.Fatal("expected advertised route")
		}
		dirs[peer] = dir
	}
	run := func(peer string) (string, error) {
		cmd := exec.CommandContext(ctx, filepath.Join(dirs[peer], "ssh"), "test@target.lab.test", "show-lab-id")
		cmd.Stdin = strings.NewReader("")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if _, err := os.Stat(filepath.Join(g.home, "credentials", "tailnet")); !os.IsNotExist(err) {
		t.Fatal("created state before SSH")
	}
	pool := g.published["lab"].network
	pool.mu.Lock()
	started := pool.nodes != nil
	pool.mu.Unlock()
	if issued.Load() != 0 || started {
		t.Fatal("discovery or session setup started a node")
	}
	first, err := run("alice")
	if err != nil || net.ParseIP(first) == nil {
		t.Fatalf("first: %q %v, issued=%d", first, err, issued.Load())
	}
	if err := exec.CommandContext(ctx, filepath.Join(dirs["alice"], "ssh"), "missing.lab.test", "show-lab-id").Run(); err == nil || issued.Load() != 1 {
		t.Fatal("unknown host connected or triggered enrollment")
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if got, err := run("alice"); err != nil || got != first {
				t.Errorf("reuse: %s %v", got, err)
			}
		})
		wg.Go(func() {
			if got, err := run("bob"); err != nil || got == first || net.ParseIP(got) == nil {
				t.Errorf("isolation: %s %v", got, err)
			}
		})
	}
	wg.Wait()
	if issued.Load() != 2 {
		t.Fatalf("concurrent registration count %d", issued.Load())
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	wrongKey, err := ssh.NewSignerFromKey(other)
	check(err)
	changed := &ssh.ServerConfig{NoClientAuth: true}
	changed.AddHostKey(wrongKey)
	active.Store(changed)
	if out, err := run("alice"); err == nil || !strings.Contains(out, "Host key verification failed") {
		t.Errorf("unexpected key check %s %v", out, err)
	}
	active.Store(cfg)
	check(g.SetEnabled(ctx, "lab", false))
	if _, err := run("alice"); err == nil {
		t.Fatal("disabled route still usable")
	}
	check(g.SetEnabled(ctx, "lab", true))
	g.mu.Lock()
	g.published["lab"].network.control = control.HTTPTestServer.URL
	g.mu.Unlock()
	if out, err := run("alice"); err != nil || out != first || issued.Load() != 2 {
		t.Fatalf("restore: %s %v, issued=%d", out, err, issued.Load())
	}
	check(g.Delete("lab"))
	if d, err := g.SSHDomains(); err != nil || len(d) > 0 {
		t.Fatal("route retained")
	}
	// Ordinary CONNECT still takes the default path.
	c, err := net.Dial("tcp", addr)
	check(err)
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", upstream.Listener.Addr(), upstream.Listener.Addr())
	status := make([]byte, 12)
	_, err = io.ReadFull(c, status)
	check(err)
	if !strings.Contains(string(status), "200") {
		t.Errorf("ordinary CONNECT failed: %s", status)
	}
}

func TestTailnetIdleTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &tailnetPool{}
		current := func() *localNode {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.nodes["user"]
		}
		a, releaseA, _ := p.acquire("user")
		_, releaseB, _ := p.acquire("user")
		releaseA()
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if current() != a {
			t.Fatal("active node was evicted")
		}
		releaseB()
		time.Sleep(9 * time.Minute)
		n, release, _ := p.acquire("user")
		if n != a {
			t.Fatal("idle node was not reused")
		}
		release()
		time.Sleep(10*time.Minute - time.Second)
		synctest.Wait()
		if current() != a {
			t.Fatal("previous timeout evicted a reused node")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if current() != nil {
			t.Fatal("did not release after 10 idle minutes")
		}
	})
}
