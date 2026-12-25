package mcphub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPrivateURLRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	impl := &mcp.Implementation{Name: "fixture", Version: "1"}
	s := mcp.NewServer(impl, nil)
	var calls atomic.Int32
	var granted atomic.Bool
	s.AddTool(&mcp.Tool{Name: "inspect", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		c := req.ClientCapabilities()
		if c == nil || c.Elicitation == nil || c.Elicitation.URL == nil || c.Elicitation.Form != nil {
			t.Error("expected only URL elicitation")
		}
		if granted.Load() {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "complete"}}}, nil
		}
		room := req.Extra.Header.Get("X-Aicat-Room")
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"authorization": &mcp.ElicitParams{
			Mode: "url", Message: "Authorize access", URL: "https://auth.example/" + room,
		}}}, nil
	})
	up := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer up.Close()
	g := New(t.TempDir())
	server := mcp.NewServer(impl, nil)
	type key struct{}
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, r mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				ctx = context.WithValue(ctx, key{}, r.GetSession().(*mcp.ServerSession).InitializeParams().ClientInfo.Name)
			}
			return next(ctx, method, r)
		}
	})
	g.SetRoomHeaders(func(ctx context.Context) map[string]string {
		id, _ := ctx.Value(key{}).(string)
		return map[string]string{"X-Aicat-Room": id}
	})
	delivered := make(chan string, 10)
	g.PresentURL = func(ctx context.Context) func(string) error {
		room, _ := ctx.Value(key{}).(string)
		if room == "" {
			return nil
		}
		return func(msg string) error {
			if !strings.Contains(msg, "fixture") || !strings.Contains(msg, "https://auth.example/"+room) {
				t.Errorf("misrouted notice for %q: %q", room, msg)
			}
			delivered <- room
			return nil
		}
	}
	g.Attach(server)
	g.Start(ctx)
	defer g.Stop()
	if err := g.Save(ctx, MCPServiceInput{Name: "fixture", URL: up.URL, Tools: []string{"inspect"}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{JSONResponse: true}))
	defer front.Close()
	call := func(room string) string {
		client, err := mcp.NewClient(&mcp.Implementation{Name: room, Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: front.URL, DisableStandaloneSSE: true, MaxRetries: -1,
		}, nil)
		if err != nil {
			t.Error(err)
			return ""
		}
		defer client.Close()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "fixture_inspect"})
		if err != nil || res.IsError || len(res.Content) != 1 {
			t.Errorf("response: %v, %v", res, err)
			return ""
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	done := make(chan string, 2)
	for _, id := range []string{"alice", "bob"} {
		go func() { done <- call(id) }()
	}
	for range 2 {
		if got := <-done; !strings.Contains(got, "等待") || strings.Contains(got, "https:") {
			t.Errorf("unexpected tool response %q", got)
		}
	}
	if calls.Load() != 2 || len(delivered) != 2 || <-delivered == <-delivered {
		t.Fatalf("calls=%d notices=%d", calls.Load(), len(delivered))
	}
	granted.Store(true)
	if call("alice") != "complete" || calls.Load() != 3 || len(delivered) > 0 {
		t.Error("manual retry failed")
	}
}

func TestRejectInvalidPrompts(t *testing.T) {
	g := New(t.TempDir())
	g.PresentURL = func(context.Context) func(string) error {
		return func(string) error { t.Fatal("sent invalid prompt"); return nil }
	}
	for _, p := range []*mcp.ElicitParams{
		{Mode: "form"}, {Mode: "url", URL: "http://bad.test", Message: "hello"},
		{Mode: "url", URL: "https://fake@bad.test", Message: "hello"},
		{Mode: "url", URL: "https://good.test", Message: "Go to https://other.test"},
		{Mode: "url", URL: "https://good.test", Message: "\u202ehello"},
	} {
		if _, err := g.presentInput(t.Context(), "fixture", &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"url": p}}); err == nil {
			t.Error("accepted invalid prompt")
		}
	}
}
