package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/agent/transport"
	layout "github.com/fishioon/aicat/internal/home"
)

// Authentication never shares a Room connection, an MCP token or the user's CLI home.
func accountClient(cmd agent.Command, o agent.Runtime) (*transport.Client, error) {
	return startCodexClient(cmd, o.Home, agent.Runtime{Home: o.Home, UseAccount: true})
}

func signedIn(ctx context.Context, c *transport.Client) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := c.Request(ctx, "account/read", map[string]bool{"refreshToken": false})
	if err != nil {
		return false, err
	}
	var resp struct{ Account *struct{ Type string } }
	if json.Unmarshal(raw, &resp) != nil {
		return false, errors.New("无法读取 Codex 账号")
	}
	return resp.Account != nil && resp.Account.Type == "chatgpt", nil
}

func login(ctx context.Context, cmd agent.Command, o agent.Runtime, open func(string) error) ([]agent.Model, error) {
	c, err := accountClient(cmd, o)
	if err != nil {
		return nil, err
	}
	defer c.Stop()
	ok, err := signedIn(ctx, c)
	if err != nil {
		return nil, err
	}
	if !ok {
		if err = startLogin(ctx, c, open); err != nil {
			return nil, err
		}
	}
	return accountModels(ctx, c)
}

func startLogin(ctx context.Context, c *transport.Client, open func(string) error) error {
	raw, err := c.Request(ctx, "account/login/start", map[string]string{"type": "chatgpt"})
	if err != nil {
		return errors.New("无法启动 Codex 登录，请重试")
	}
	var start struct{ Type, LoginID, AuthURL string }
	if json.Unmarshal(raw, &start) != nil || start.Type != "chatgpt" || start.LoginID == "" {
		return errors.New("Codex 登录响应无效")
	}
	finished := false
	defer func() {
		if !finished {
			stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = c.Request(stop, "account/login/cancel", map[string]string{"loginId": start.LoginID})
		}
	}()
	link, err := url.Parse(start.AuthURL)
	if err != nil || link.Scheme != "https" || link.Host != "auth.openai.com" || link.User != nil || open == nil {
		return errors.New("Codex 登录地址无效")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err = open(start.AuthURL); err != nil {
		return errors.New("无法打开浏览器，请重试")
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.Done:
			return errors.New("Codex 登录进程已退出")
		case event := <-c.Events:
			if event.Method != "account/login/completed" {
				continue
			}
			var done struct {
				LoginID string
				Success bool
			}
			if json.Unmarshal(event.Params, &done) != nil || done.LoginID != start.LoginID {
				continue
			}
			finished = true
			if !done.Success {
				return errors.New("Codex 登录未完成，请重试")
			}
			return nil
		}
	}
}

func logout(ctx context.Context, cmd agent.Command, o agent.Runtime) error {
	c, err := accountClient(cmd, o)
	if err != nil {
		return err
	}
	defer c.Stop()
	_, err = c.Request(ctx, "account/logout", nil)
	return err
}

func requireAccount(ctx context.Context, c *transport.Client) error {
	ok, err := signedIn(ctx, c)
	if err != nil {
		return err
	}
	if !ok {
		return agent.ErrSignInRequired
	}
	return nil
}

func (r *codexRunner) ListModels(ctx context.Context, cmd agent.Command, _ string) ([]agent.Model, error) {
	if !r.options.UseAccount {
		return nil, errors.New("请先登录 ChatGPT")
	}
	workspace := layout.Rooms(r.options.Home)
	if err := os.MkdirAll(workspace, 0700); err != nil {
		return nil, err
	}
	c, err := r.connect(ctx, cmd, workspace)
	if err != nil {
		return nil, err
	}
	return accountModels(ctx, c)
}

func accountModels(ctx context.Context, c *transport.Client) ([]agent.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := requireAccount(ctx, c); err != nil {
		return nil, err
	}
	var models []agent.Model
	seen, cursors := map[string]bool{}, map[string]bool{}
	params := map[string]any{"includeHidden": false}
	for {
		raw, err := c.Request(ctx, "model/list", params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []struct {
				ID, Model, DisplayName string
				Hidden, IsDefault      bool
			}
			NextCursor string
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, errors.New("Codex 模型列表无效")
		}
		for _, m := range page.Data {
			id := cmp.Or(m.Model, m.ID)
			if m.Hidden || id == "" || seen[id] {
				continue
			}
			seen[id] = true
			models = append(models, agent.Model{Model: id, DisplayName: cmp.Or(m.DisplayName, id), IsDefault: m.IsDefault})
		}
		if page.NextCursor == "" {
			break
		}
		if cursors[page.NextCursor] {
			return nil, errors.New("Codex 模型列表分页异常")
		}
		cursors[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
	if len(models) == 0 {
		return nil, errors.New("此 Codex 账号没有可用模型")
	}
	return models, nil
}
