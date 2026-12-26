package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/scheduler"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubRooms struct {
	sent []string
}

func (s *stubRooms) ListRoomModels(context.Context, string) ([]agent.Model, error) { return nil, nil }
func (s *stubRooms) SetRoomModel(context.Context, string, string) error            { return nil }
func (s *stubRooms) ReadRoomByID(context.Context, string) (messages.RoomSummary, error) {
	return messages.RoomSummary{}, nil
}
func (s *stubRooms) ListRooms(context.Context) ([]messages.RoomSummary, error) {
	return []messages.RoomSummary{}, nil
}
func (s *stubRooms) SendRoomMessage(_ context.Context, roomID, text string) (messages.Receipt, error) {
	s.sent = append(s.sent, roomID+":"+text)
	return messages.Receipt{Status: "sent"}, nil
}
func (s *stubRooms) SendRoomFile(context.Context, string, string) (messages.Receipt, error) {
	return messages.Receipt{Status: "sent"}, nil
}
func (s *stubRooms) GetRoomMedia(context.Context, string, string) (messages.RoomMedia, error) {
	return messages.RoomMedia{Status: "unavailable"}, nil
}
func (s *stubRooms) RelayDirectMessage(context.Context, string, messages.RelayRequest) (messages.RelayResult, error) {
	return messages.RelayResult{Status: "no_direct_room"}, nil
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	return t.base.RoundTrip(req)
}

func TestShutdownEndsMCPEventStream(t *testing.T) {
	runCtx, stop := context.WithCancel(t.Context())
	defer stop()
	home := t.TempDir()
	token, err := Token(home)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(runCtx, home, token, nil, nil, nil, nil, NewRoomTokens(), config.Prompts{}, nil, func(*mcp.Server, ...string) {})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: map[string]string{"Authorization": "Bearer " + token}}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: srv.URL, HTTPClient: client, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", session.ID())
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	stop()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("stream did not end cleanly on shutdown: %v", err)
	}
}

func TestRoomUsernameIsOptionalMetadata(t *testing.T) {
	tokens := NewRoomTokens()
	headers := map[string]string{"X-Aicat-Room": "room", "X-Aicat-Channel": "test", "X-Aicat-Account-Id": "bot"}
	token := tokens.Issue(headers)
	for _, name := range []string{"alias", "other%20name", "%zz", ""} {
		headers["X-Aicat-Username"] = name
		if tokens.Issue(headers) != token {
			t.Fatal("login alias changed room token")
		}
		req := http.Header{}
		req.Set("Authorization", "Bearer "+token)
		req.Set("X-Aicat-Room", "room")
		req.Set("X-Aicat-Username", "client-supplied")
		scope := resolveAuthScope(req, "", tokens)
		forwarded := RoomHeadersFromContext(withAuthScope(t.Context(), scope))
		if !scope.isRoom || forwarded["X-Aicat-Username"] != name || forwarded["X-Aicat-Account-Id"] != "bot" {
			t.Fatalf("unexpected upstream context: %v", forwarded)
		}
	}
	headers["X-Aicat-Account-Id"] = "other-bot"
	if tokens.Issue(headers) == token {
		t.Fatal("account change retained room token")
	}
}

func TestRoomTokenIsolationAndDefaultRoom(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	home := t.TempDir()
	flows, err := traffic.New(traffic.Options{})
	if err != nil {
		t.Fatal(err)
	}
	providers, err := provider.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	sched, err := scheduler.Open(home, func(context.Context, string) error { return nil }, func(context.Context, string, scheduler.Occurrence) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	rooms := &stubRooms{}
	roomTokens := NewRoomTokens()

	prompts := config.Prompts{MCP: "custom host", Tools: map[string]string{"messages_send": "custom send", "traffic_list": "hidden"}}
	adminToken, err := Token(home)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(ctx, home, adminToken, flows, rooms, providers, sched, roomTokens, prompts, func() string { return "external instructions" }, func(*mcp.Server, ...string) {})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	roomA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	roomB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	roomAToken := roomTokens.Issue(map[string]string{
		"X-Aicat-Room":       roomA,
		"X-Aicat-Channel":    "wecom-local",
		"X-Aicat-Account-Id": "bot",
	})

	connect := func(hdrs map[string]string) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: srv.URL,
			HTTPClient: &http.Client{
				Transport: headerTransport{base: http.DefaultTransport, headers: hdrs},
			},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Forging X-Aicat-Room to roomB with roomA's token must be rejected (401).
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, nil)
	req.Header.Set("Authorization", "Bearer "+roomAToken)
	req.Header.Set("X-Aicat-Room", roomB)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for mismatched room ID + token, got %d", resp.StatusCode)
	}

	// Rotating caller on roomA replaces the single entry and invalidates the old token.
	roomATokenRotated := roomTokens.Issue(map[string]string{
		"X-Aicat-Room":          roomA,
		"X-Aicat-Channel":       "wecom-local",
		"X-Aicat-Account-Id":    "bot",
		"X-Aicat-Peer":          "alice",
		"X-Aicat-Peer-Identity": "corp/alice",
	})
	if roomATokenRotated == roomAToken {
		t.Fatal("expected token rotation on caller change")
	}
	if _, ok := roomTokens.Verify(roomA, roomAToken); ok {
		t.Fatal("old room token should be invalidated after rotation")
	}
	if len(roomTokens.byRoom) != 1 {
		t.Fatalf("expected 1 entry in byRoom, got %d", len(roomTokens.byRoom))
	}

	roomClient := connect(map[string]string{
		"Authorization": "Bearer " + roomATokenRotated,
		"X-Aicat-Room":  roomA,
	})
	defer roomClient.Close()

	list, err := roomClient.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if roomClient.InitializeResult().Instructions != "custom host\n\nexternal instructions" {
		t.Fatal("custom host and external MCP instructions must coexist")
	}
	var roomToolNames []string
	for _, tool := range list.Tools {
		if tool.Name == "messages_send" {
			if tool.Description != "custom send" {
				t.Fatal("custom tool description missing")
			}
			props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
			if len(props) != 2 || props["text"] == nil || props["file"] == nil {
				t.Fatalf("Room replies should only expose text and file: %v", props)
			}
		}
		roomToolNames = append(roomToolNames, tool.Name)
	}
	for forbidden := range adminOnlyTools {
		if slices.Contains(roomToolNames, forbidden) {
			t.Fatalf("room session should not see admin tool %q", forbidden)
		}
	}
	if !slices.Contains(roomToolNames, "messages_send") || !slices.Contains(roomToolNames, "rooms_get") {
		t.Fatalf("room session missing expected room tools: %v", roomToolNames)
	}

	if res, err := roomClient.CallTool(ctx, &mcp.CallToolParams{Name: "rooms_list", Arguments: json.RawMessage(`{}`)}); err == nil && !res.IsError {
		t.Fatalf("room session should not be able to call rooms_list: %+v", res)
	}
	if res, err := roomClient.CallTool(ctx, &mcp.CallToolParams{Name: "traffic_list", Arguments: json.RawMessage(`{}`)}); err == nil && !res.IsError {
		t.Fatalf("room session should not be able to call traffic_list: %+v", res)
	}

	// The room token determines where replies go.
	res, err := roomClient.CallTool(ctx, &mcp.CallToolParams{Name: "messages_send", Arguments: json.RawMessage(`{"text":"hello-self"}`)})
	if err != nil || res.IsError {
		t.Fatalf("messages_send without target_room_id failed: %v %+v", err, res)
	}
	if len(rooms.sent) != 1 || rooms.sent[0] != roomA+":hello-self" {
		t.Fatalf("sent = %v, want [%s:hello-self]", rooms.sent, roomA)
	}

	// Explicit cross-room target must be rejected.
	if res, err := roomClient.CallTool(ctx, &mcp.CallToolParams{Name: "messages_send", Arguments: json.RawMessage(`{"target_room_id":"` + roomB + `","text":"cross"}`)}); err == nil && !res.IsError {
		t.Fatalf("room session should not be able to send to another room: %+v", res)
	}
	if len(rooms.sent) != 1 {
		t.Fatalf("cross-room send should not have executed: %v", rooms.sent)
	}

	// Another principal (admin or roomB) must not be able to hijack roomA's Mcp-Session-Id.
	hijackReq, _ := http.NewRequestWithContext(ctx, http.MethodDelete, srv.URL, nil)
	hijackReq.Header.Set("Authorization", "Bearer "+adminToken)
	hijackReq.Header.Set("Mcp-Session-Id", roomClient.ID())
	hijackResp, err := http.DefaultClient.Do(hijackReq)
	if err != nil {
		t.Fatal(err)
	}
	hijackResp.Body.Close()
	if hijackResp.StatusCode == http.StatusOK || hijackResp.StatusCode == http.StatusNoContent {
		t.Fatalf("expected cross-principal session hijack to fail, got %d", hijackResp.StatusCode)
	}

	// Admin client sees all tools and can send to roomB explicitly.
	adminClient := connect(map[string]string{"Authorization": "Bearer " + adminToken})
	defer adminClient.Close()

	adminList, err := adminClient.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var adminToolNames []string
	for _, tool := range adminList.Tools {
		if tool.Name == "messages_send" {
			props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
			if props["target_room_id"] == nil {
				t.Fatal("admin sends require a destination")
			}
		}
		adminToolNames = append(adminToolNames, tool.Name)
	}
	for expected := range adminOnlyTools {
		if !slices.Contains(adminToolNames, expected) {
			t.Fatalf("admin session missing tool %q", expected)
		}
	}
	if res, err := adminClient.CallTool(ctx, &mcp.CallToolParams{Name: "messages_send", Arguments: json.RawMessage(`{"text":"no-room"}`)}); err == nil && !res.IsError {
		t.Fatalf("admin session must specify target_room_id: %+v", res)
	}
	if res, err := adminClient.CallTool(ctx, &mcp.CallToolParams{Name: "messages_send", Arguments: json.RawMessage(`{"target_room_id":"` + roomB + `","text":"admin-msg"}`)}); err != nil || res.IsError {
		t.Fatalf("admin messages_send to roomB failed: %v %+v", err, res)
	}
	if len(rooms.sent) != 2 || rooms.sent[1] != roomB+":admin-msg" {
		t.Fatalf("sent = %v", rooms.sent)
	}
}
