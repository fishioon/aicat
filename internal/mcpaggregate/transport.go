package mcpaggregate

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("Authorization")
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(req)
}

func validateConnection(in MCPServiceInput) error {
	if (in.URL == "") == (in.Command == "") {
		return errors.New("specify an HTTP URL or a stdio command")
	}
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("invalid MCP HTTP URL")
		}
	} else if strings.TrimSpace(in.Command) == "" || in.Token != "" {
		return errors.New("invalid stdio configuration")
	}
	return nil
}

func connect(ctx context.Context, in MCPServiceInput) (*mcp.ClientSession, func(), error) {
	if err := validateConnection(in); err != nil {
		return nil, nil, err
	}
	var transport mcp.Transport
	cleanup := func() {}
	if in.URL != "" {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil
		cleanup = base.CloseIdleConnections
		transport = &mcp.StreamableClientTransport{Endpoint: in.URL, HTTPClient: &http.Client{
			Transport:     bearerTransport{base: base, token: in.Token},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}, DisableStandaloneSSE: true, MaxRetries: -1}
	} else {
		cmd := exec.Command(in.Command, in.Args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
		transport = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "aicat", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return s, func() { defer cleanup(); _ = s.Close() }, nil
}
