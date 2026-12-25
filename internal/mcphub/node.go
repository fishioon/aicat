package mcphub

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/ssh"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
)

var denied = errors.New("device access unavailable")
var ownerID = regexp.MustCompile("^[1-9][0-9]*$")

const idleTimeout = 10 * time.Minute

type enrollment struct {
	mcp.ResultBase
	Owner    string `json:"owner"`
	Hostname string `json:"hostname"`
	AuthKey  string `json:"authKey"`
}

type callerKey struct{}

func enrollmentHeaders(ctx context.Context) map[string]string {
	h, _ := ctx.Value(callerKey{}).(map[string]string)
	return h
}

// Only the validated caller and the approved service select a state directory.
// Room tokens rotate across restarts and must not be used as a persistent key.
type tailnetPool struct {
	session                *mcp.ClientSession
	closeSession           func()
	control, root, service string
	mu                     sync.Mutex
	closed                 bool
	nodes                  map[string]*localNode
}

type localNode struct {
	mu     sync.Mutex
	server *tsnet.Server
	pin    nodePin
	// Protected by the pool lock, including callers waiting for startup.
	users int
	timer *time.Timer
}

func (n *localNode) stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.server != nil {
		n.server.Close()
		n.server = nil
	}
}

func (p *tailnetPool) close() {
	p.mu.Lock()
	p.closed = true
	nodes := p.nodes
	p.nodes = nil
	for _, n := range nodes {
		if n.timer != nil {
			n.timer.Stop()
		}
	}
	p.mu.Unlock()
	p.closeSession()
	for _, n := range nodes {
		n.stop()
	}
}

func (p *tailnetPool) acquire(dir string) (*localNode, func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, nil, denied
	}
	if p.nodes == nil {
		p.nodes = map[string]*localNode{}
	}
	n := p.nodes[dir]
	if n == nil {
		n = &localNode{}
		p.nodes[dir] = n
	}
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	n.users++
	return n, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		n.users--
		if n.users != 0 || p.closed {
			return
		}
		var timer *time.Timer
		timer = time.AfterFunc(idleTimeout, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.closed || n.timer != timer {
				return
			}
			// Finish shutdown before the next startup may open the same state.
			n.stop()
			delete(p.nodes, dir)
		})
		n.timer = timer
	}, nil
}

func (p *tailnetPool) dialSSH(ctx context.Context, h map[string]string, host string) (net.Conn, []byte, func(), error) {
	binding, _ := json.Marshal([]string{p.service, p.control, h["X-Aicat-Channel"], h["X-Aicat-Account-Id"], h["X-Aicat-Peer"], h["X-Aicat-Peer-Identity"]})
	dir := filepath.Join(p.root, fmt.Sprintf("%x", sha256.Sum256(binding)))
	n, release, err := p.acquire(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	srv, st, err := n.network(ctx, p, h, dir)
	if err != nil {
		release()
		return nil, nil, nil, err
	}
	dst, err := resolve(st, host)
	if err != nil {
		release()
		return nil, nil, nil, err
	}
	c, err := dial(ctx, srv, dst.ip)
	if err != nil {
		release()
		return nil, nil, nil, err
	}
	return c, dst.keys, release, nil
}

// Only a successful registration publishes a state directory. Never persist
// the enrollment secret. An interrupted first run may leave partial state.
type nodePin struct{ Owner, Hostname, NodeID, Dir string }

func (n *localNode) network(ctx context.Context, p *tailnetPool, h map[string]string, dir string) (*tsnet.Server, *ipnstate.Status, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if n.server == nil {
		for _, k := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE", "TS_CONTROL_URL", "TSNET_FORCE_LOGIN"} {
			if os.Getenv(k) != "" {
				return nil, nil, denied
			}
		}
		var pin nodePin
		err := readPin(dir, &pin)
		if err == nil {
			n.pin = pin
			n.server = p.server(filepath.Join(dir, pin.Dir), pin.Hostname, "")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}
	if n.server != nil {
		st, err := status(ctx, n.server)
		if err == nil && matches(st, n.pin) {
			return n.server, st, nil
		}
		if !needsLogin(st) {
			return nil, nil, denied
		}
		// A confirmed invalid identity cannot carry active sessions.
		n.server.Close()
		n.server = nil
	}
	result, err := mcp.CallCustomMethod[*mcp.ParamsBase, *enrollment](context.WithValue(ctx, callerKey{}, h), p.session, enrollMethod, &mcp.ParamsBase{})
	if err != nil || result == nil || result.AuthKey == "" || !ownerID.MatchString(result.Owner) || !validTargetName(result.Hostname) {
		return nil, nil, denied
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	state, err := os.MkdirTemp(dir, "node-")
	if err != nil {
		return nil, nil, err
	}
	pin := nodePin{Owner: result.Owner, Hostname: result.Hostname, Dir: filepath.Base(state)}
	srv := p.server(state, pin.Hostname, result.AuthKey)
	st, err := srv.Up(ctx)
	if err != nil || !matches(st, pin) {
		srv.Close()
		os.RemoveAll(state)
		return nil, nil, denied
	}
	pin.NodeID = string(st.Self.ID)
	if err = fileio.WriteJSONAtomic(filepath.Join(dir, "identity.json"), pin); err != nil {
		srv.Close()
		return nil, nil, err
	}
	if n.pin.Dir != "" && n.pin.Dir != pin.Dir {
		os.RemoveAll(filepath.Join(dir, n.pin.Dir))
	}
	n.server, n.pin = srv, pin
	return srv, st, nil
}

func readPin(dir string, pin *nodePin) error {
	b, err := os.ReadFile(filepath.Join(dir, "identity.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(b, pin) != nil || !ownerID.MatchString(pin.Owner) || !validTargetName(pin.Hostname) || pin.NodeID == "" || !strings.HasPrefix(pin.Dir, "node-") || filepath.Base(pin.Dir) != pin.Dir {
		return denied
	}
	_, err = os.Stat(filepath.Join(dir, pin.Dir, "tailscaled.state"))
	return err
}

func (p *tailnetPool) server(dir, name, key string) *tsnet.Server {
	return &tsnet.Server{Dir: dir, ControlURL: p.control, Hostname: name, AuthKey: key, Logf: logger.Discard, UserLogf: logger.Discard}
}

func status(ctx context.Context, srv *tsnet.Server) (*ipnstate.Status, error) {
	lc, err := srv.LocalClient()
	if err != nil {
		return nil, denied
	}
	st, err := lc.Status(ctx)
	if err != nil || st.BackendState == "Running" || needsLogin(st) {
		return st, err
	}
	// NeedsLogin can be transient during startup, and Up alone waits forever
	// when interactive login is required. Confirm the state before re-enrolling.
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if st, err = srv.Up(wait); err == nil {
		return st, nil
	}
	return lc.Status(ctx)
}

func needsLogin(st *ipnstate.Status) bool {
	return st != nil && (st.BackendState == "NeedsLogin" && st.AuthURL != "" || st.Self != nil && expired(st.Self))
}

func matches(st *ipnstate.Status, pin nodePin) bool {
	return st != nil && st.BackendState == "Running" && st.AuthURL == "" && st.Self != nil && st.Self.ID != "" &&
		(pin.NodeID == "" || pin.NodeID == string(st.Self.ID)) && !st.Self.IsTagged() && !expired(st.Self) &&
		strconv.FormatInt(int64(st.Self.UserID), 10) == pin.Owner
}

func expired(p *ipnstate.PeerStatus) bool {
	return p.Expired || (p.KeyExpiry != nil && !p.KeyExpiry.IsZero() && p.KeyExpiry.Before(time.Now()))
}

type target struct {
	ip   netip.Addr
	keys []byte
}

// Never hand an untrusted name to DNS or route via a subnet router.
func resolve(st *ipnstate.Status, host string) (target, error) {
	var match *ipnstate.PeerStatus
	host = strings.TrimSuffix(host, ".")
	if !validTargetName(host) {
		return target{}, denied
	}
	for _, p := range st.Peer {
		if p == nil || p.DNSName == "" {
			continue
		}
		name := strings.TrimSuffix(p.DNSName, ".")
		if !strings.EqualFold(host, name) {
			continue
		}
		if match != nil {
			return target{}, denied
		}
		match = p
	}
	if match == nil || match.ID == "" || expired(match) || !match.Online || len(match.TailscaleIPs) == 0 {
		return target{}, denied
	}
	dst := target{ip: match.TailscaleIPs[0]}
	for _, data := range match.SSH_HostKeys {
		k, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(data))
		if err == nil && len(rest) == 0 {
			dst.keys = append(dst.keys, host+" "...)
			dst.keys = append(dst.keys, ssh.MarshalAuthorizedKey(k)...)
		}
	}
	if !dst.ip.IsValid() || len(dst.keys) == 0 {
		return target{}, denied
	}
	return dst, nil
}

func dial(ctx context.Context, srv *tsnet.Server, ip netip.Addr) (net.Conn, error) {
	conn, err := srv.Dial(ctx, "tcp", netip.AddrPortFrom(ip, 22).String())
	if err != nil {
		return nil, err
	}
	local, err := netip.ParseAddrPort(conn.LocalAddr().String())
	a, b := srv.TailscaleIPs()
	if err != nil || !local.IsValid() || (local.Addr() != a && local.Addr() != b) {
		conn.Close()
		return nil, denied
	}
	return conn, nil
}
