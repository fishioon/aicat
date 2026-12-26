package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/kit"
)

const responsesURL = "https://chatgpt.com/backend-api/codex/responses"

var upstream = &http.Client{
	Transport: kit.DirectTransport(), Timeout: 15 * time.Minute,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Only the extension's app-server owns the login and refresh token. Neither
// client headers nor the original URL cross this boundary.
func (r *codexRunner) RequestModel(ctx context.Context, cmd agent.Command, model, api string, q map[string]json.RawMessage) (*http.Response, error) {
	if !r.options.UseAccount || cmd.AccountSession == "" {
		return nil, agent.ErrSignInRequired
	}
	body, stream, err := requestBody(model, api, q)
	if err != nil {
		return nil, err
	}
	c, err := r.connect(ctx, cmd, filepath.Join(r.options.Home, "rooms"))
	if err != nil {
		return nil, errors.New("无法连接 Codex 账号服务")
	}
	res, err := send(ctx, c, upstream, body)
	if err != nil {
		return nil, err
	}
	return adaptResponse(res, api, stream)
}

func send(ctx context.Context, c *transport.Client, client *http.Client, body []byte) (*http.Response, error) {
	for _, refresh := range []bool{false, true} {
		authCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		raw, err := c.Request(authCtx, "getAuthStatus", map[string]bool{"includeToken": true, "refreshToken": refresh})
		cancel()
		if err != nil {
			return nil, errors.New("无法读取 Codex 登录状态")
		}
		var auth struct{ AuthMethod, AuthToken string }
		if json.Unmarshal(raw, &auth) != nil || auth.AuthMethod != "chatgpt" || auth.AuthToken == "" {
			return nil, agent.ErrSignInRequired
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, responsesURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Authorization", "Bearer "+auth.AuthToken)
		req.Header.Set("OpenAI-Beta", "responses=experimental")
		req.Header.Set("User-Agent", "AICat")
		if id := workspaceID(auth.AuthToken); id != "" {
			req.Header.Set("ChatGPT-Account-Id", id)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("无法连接 ChatGPT")
		}
		// ChatGPT sometimes omits Content-Type on a successful event stream.
		if ct := res.Header.Get("Content-Type"); res.StatusCode == http.StatusOK && (ct == "" || strings.HasPrefix(ct, "text/event-stream")) {
			return res, nil
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			return nil, fmt.Errorf("ChatGPT 请求失败（HTTP %d）", res.StatusCode)
		}
	}
	return nil, agent.ErrSignInRequired
}

// This claim selects the workspace, never authorizes a local request.
func workspaceID(token string) string {
	_, tail, _ := strings.Cut(token, ".")
	encoded, _, _ := strings.Cut(tail, ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var claims struct {
		Auth struct {
			ID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	return claims.Auth.ID
}

func adaptResponse(res *http.Response, api string, stream bool) (*http.Response, error) {
	out := &http.Response{StatusCode: 200, Header: make(http.Header)}
	if stream {
		out.Header.Set("Content-Type", "text/event-stream")
		if api == "responses" {
			out.Body = res.Body
			return out, nil
		}
		reader, writer := io.Pipe()
		out.Body = reader
		go func() {
			defer res.Body.Close()
			_, err := readEvents(res.Body, api, writer)
			writer.CloseWithError(err)
		}()
		return out, nil
	}
	defer res.Body.Close()
	data, err := readEvents(res.Body, api, nil)
	if err != nil {
		return nil, err
	}
	out.Header.Set("Content-Type", "application/json")
	out.Body = io.NopCloser(bytes.NewReader(data))
	return out, nil
}
