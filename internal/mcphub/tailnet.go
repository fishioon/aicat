package mcphub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const enrollMethod = tailnetExtension + "/enroll"
const tailnetExtension = "ai.netcat/tailnet"

type TailnetRoute struct {
	ControlURL string   `json:"controlURL" yaml:"controlURL"`
	Domains    []string `json:"domains" yaml:"domains"`
}

var invalidRoute = errors.New("invalid MCP Tailnet route")

func discoverRoute(endpoint string, session *mcp.ClientSession) (*TailnetRoute, error) {
	caps := session.InitializeResult().Capabilities
	if caps == nil || caps.Extensions[tailnetExtension] == nil {
		return nil, nil
	}
	data, err := json.Marshal(caps.Extensions[tailnetExtension])
	var route TailnetRoute
	if err != nil || json.Unmarshal(data, &route) != nil {
		return nil, invalidRoute
	}
	return &route, validateRoutes([]savedTarget{{Target: Target{URL: endpoint, Tailnet: &route, Enabled: true}}})
}

func validateRoutes(targets []savedTarget) error {
	var suffixes []string
	for _, t := range targets {
		p := t.Tailnet
		if p == nil {
			continue
		}
		u, err := url.Parse(p.ControlURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || p.ControlURL != "https://"+u.Host ||
			!strings.HasPrefix(t.URL, "https://") || len(p.Domains) == 0 {
			return invalidRoute
		}
		for _, pattern := range p.Domains {
			domain, ok := strings.CutPrefix(pattern, "*.")
			if !ok || !validTargetName(domain) || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil {
				return invalidRoute
			}
			if !t.Enabled {
				continue
			}
			suffix := "." + domain
			for _, other := range suffixes {
				if strings.HasSuffix(other, suffix) || strings.HasSuffix(suffix, other) {
					return errors.New("overlapping MCP Tailnet domains")
				}
			}
			suffixes = append(suffixes, suffix)
		}
	}
	return nil
}

// Keep approved names on the private path even while discovery is unavailable.
func (g *Gateway) SSHDomains() ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, err := readTargets(g.home)
	var domains []string
	for _, t := range targets {
		if t.Enabled && t.Tailnet != nil {
			domains = append(domains, t.Tailnet.Domains...)
		}
	}
	return domains, err
}

func (g *Gateway) tailnetFor(host string) *publishedTarget {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pub := range g.published {
		if p := pub.target.Tailnet; p != nil {
			for _, pattern := range p.Domains {
				if strings.HasSuffix(host, pattern[1:]) {
					return pub
				}
			}
		}
	}
	return nil
}

func (g *Gateway) HandleConnect(verify func(string, string) map[string]string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		host, port, _ := net.SplitHostPort(r.Host)
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		room := r.Header.Get("X-Aicat-Room")
		if port != "22" && room == "" {
			return false
		}
		pub := g.tailnetFor(host)
		if pub == nil && room == "" {
			return false
		}
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return true
		}
		defer c.Close()
		token, _ := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Bearer ")
		headers := verify(room, token)
		if headers == nil || pub == nil || !validTargetName(host) || port != "22" || r.RequestURI != r.Host ||
			r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n")
			return true
		}
		ctx, cancel := context.WithTimeout(pub.lifetime, 35*time.Second)
		defer cancel()
		upstream, keys, release, err := pub.network.dialSSH(ctx, headers, host)
		if err != nil {
			io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
			return true
		}
		defer release()
		defer upstream.Close()
		stop := context.AfterFunc(pub.lifetime, func() { upstream.Close(); c.Close() })
		defer stop()
		if fileio.ReplaceCache(filepath.Join(g.sshDir(token), "host-"+host), keys) != nil {
			return true
		}
		if ctx.Err() != nil {
			return true
		}
		if _, err = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return true
		}
		go func() { io.Copy(upstream, rw.Reader); upstream.Close() }()
		io.Copy(c, upstream)
		return true
	}
}
