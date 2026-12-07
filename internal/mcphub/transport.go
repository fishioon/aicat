package mcphub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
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

type connectSpec struct {
	URL           string
	Command       string
	Args          []string
	Auth          string
	Token         string
	Env           map[string]string
	OAuth         *OAuthState
	Interactive   bool
	OnOAuthUpdate func(*OAuthState)
}

func validateConnection(spec connectSpec) error {
	if (spec.URL == "") == (spec.Command == "") {
		return errors.New("specify an HTTP URL or a stdio command")
	}
	if spec.URL != "" {
		u, err := url.Parse(spec.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("invalid MCP HTTP URL")
		}
		if spec.Auth != "" && spec.Auth != AuthNone && spec.Auth != AuthBearer && spec.Auth != AuthOAuth {
			return errors.New("invalid MCP authentication mode")
		}
	} else {
		if strings.TrimSpace(spec.Command) == "" {
			return errors.New("invalid stdio configuration")
		}
	}
	return nil
}

func stdioEnv(extra map[string]string) []string {
	merged := map[string]string{}
	for _, key := range []string{"PATH", "HOME", "USER", "TMPDIR", "LANG", "LC_ALL"} {
		if value, ok := os.LookupEnv(key); ok {
			merged[key] = value
		}
	}
	for k, v := range extra {
		k = strings.TrimSpace(k)
		if k != "" {
			merged[k] = v
		}
	}
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}

func connect(ctx context.Context, spec connectSpec) (*mcp.ClientSession, func(), error) {
	if err := validateConnection(spec); err != nil {
		return nil, nil, err
	}
	var transport mcp.Transport
	cleanups := []func(){}
	cleanup := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
	if spec.URL != "" {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil
		cleanups = append(cleanups, base.CloseIdleConnections)
		httpClient := &http.Client{
			Transport:     base,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		var oauthHandler auth.OAuthHandler
		switch spec.Auth {
		case AuthBearer:
			httpClient.Transport = bearerTransport{base: base, token: spec.Token}
		case AuthOAuth:
			oauthClient := &http.Client{Transport: base}
			if spec.Interactive {
				h, stopCallback, err := newInteractiveOAuthHandler(oauthClient, spec.OAuth, spec.OnOAuthUpdate)
				if err != nil {
					cleanup()
					return nil, nil, err
				}
				cleanups = append(cleanups, stopCallback)
				oauthHandler = h
			} else {
				src := tokenSourceFromState(context.Background(), oauthClient, spec.OAuth, spec.OnOAuthUpdate)
				oauthHandler = &nonInteractiveOAuthHandler{source: src}
			}
		}
		transport = &mcp.StreamableClientTransport{
			Endpoint:             spec.URL,
			HTTPClient:           httpClient,
			OAuthHandler:         oauthHandler,
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}
	} else {
		cmd := exec.Command(spec.Command, spec.Args...)
		cmd.Env = stdioEnv(spec.Env)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		transport = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "aicat", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return s, func() { defer cleanup(); _ = s.Close() }, nil
}
