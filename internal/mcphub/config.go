package mcphub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/config"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Target struct {
	Tailnet *TailnetRoute `json:"tailnet,omitempty" yaml:"tailnet,omitempty"`
	Name    string        `json:"name" yaml:"name"`
	URL     string        `json:"url" yaml:"url,omitempty"`
	Command string        `json:"command" yaml:"command,omitempty"`
	Args    []string      `json:"args" yaml:"args,omitempty"`
	Tools   []string      `json:"tools" yaml:"tools"`
	Enabled bool          `json:"enabled" yaml:"enabled"`
}

type MCPServiceInput struct {
	Tailnet  *TailnetRoute `json:"tailnet,omitempty"`
	Name     string        `json:"name"`
	Previous string        `json:"previous"`
	URL      string        `json:"url"`
	Command  string        `json:"command"`
	Args     []string      `json:"args"`
	Tools    []string      `json:"tools"`
	Enabled  bool          `json:"enabled"`
	Token    string        `json:"token"`
}

type savedTarget struct {
	Target     `yaml:",inline"`
	Credential string `yaml:"credential,omitempty"`
}

func readTargets(home string) ([]savedTarget, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	node := cfg.MCP.Targets
	disabled := false
	if node.IsZero() {
		legacy := cfg.Extensions["mcp"]
		if legacy.Values["targets"] == nil {
			return nil, nil
		}
		if err := node.Encode(legacy.Values["targets"]); err != nil {
			return nil, err
		}
		// A disabled legacy extension must not start saved commands or connections.
		disabled = !legacy.Enabled
	}
	var targets []savedTarget
	if err := node.Decode(&targets); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(targets))
	for i, t := range targets {
		if disabled {
			targets[i].Enabled = false
		}
		if !validTargetName(t.Name) || seen[t.Name] {
			return nil, errors.New("invalid or duplicate MCP target name")
		}
		seen[t.Name] = true
	}
	return targets, validateRoutes(targets)
}

func writeTargets(home string, targets []savedTarget) error {
	if err := validateRoutes(targets); err != nil {
		return err
	}
	return config.SetMCPTargets(home, targets)
}

func readToken(home, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if filepath.Base(ref) != ref || ref == "." || ref == ".." {
		return "", errors.New("invalid MCP credential reference")
	}
	b, err := os.ReadFile(filepath.Join(layout.MCP(home), ref))
	return string(b), err
}

func storeToken(home, token string) (string, error) {
	dir := layout.MCP(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "token-")
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(token)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return filepath.Base(f.Name()), nil
}

func removeToken(home, ref string) {
	if ref != "" && filepath.Base(ref) == ref {
		_ = os.Remove(filepath.Join(layout.MCP(home), ref))
	}
}

type bearerTransport struct {
	base        http.RoundTripper
	token       string
	roomHeaders func(context.Context) map[string]string
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("Authorization")
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if b.roomHeaders != nil {
		for k, v := range b.roomHeaders(req.Context()) {
			req.Header.Set(k, v)
		}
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

func connect(ctx context.Context, in MCPServiceInput, roomHeaders func(context.Context) map[string]string, allowURL bool) (*mcp.ClientSession, func(), error) {
	if err := validateConnection(in); err != nil {
		return nil, nil, err
	}
	var transport mcp.Transport
	cleanup := func() {}
	if in.URL != "" {
		base := kit.DirectTransport()
		cleanup = base.CloseIdleConnections
		transport = &mcp.StreamableClientTransport{
			Endpoint: in.URL,
			HTTPClient: &http.Client{
				Transport:     bearerTransport{base: base, token: in.Token, roomHeaders: roomHeaders},
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}
	} else {
		cmd := exec.Command(in.Command, in.Args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
		transport = &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}
	}
	var opts mcp.ClientOptions
	if allowURL {
		// A Room user replies in a later turn. The SDK's automatic round trip
		// would immediately resubmit the tool before the user could respond.
		opts.Capabilities = &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}}
		opts.MultiRoundTrip = &mcp.MultiRoundTripOptions{Disabled: true}
	}
	if in.URL != "" {
		if opts.Capabilities == nil {
			opts.Capabilities = &mcp.ClientCapabilities{}
		}
		opts.Capabilities.Extensions = map[string]any{tailnetExtension: map[string]any{}}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "aicat", Version: "1"}, &opts)
	if in.URL != "" {
		if err := mcp.AddSendingCustomMethod[*mcp.ParamsBase, *enrollment](client, enrollMethod); err != nil {
			return nil, nil, err
		}
	}
	s, err := client.Connect(ctx, transport, nil)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return s, func() { defer cleanup(); _ = s.Close() }, nil
}
