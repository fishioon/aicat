package workbuddy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/extension/cliagent"
	"github.com/fishioon/aicat/internal/fileio"
)

//go:embed auth/*
var plugin embed.FS

type accountDriver struct {
	agent.Driver
	home string
}

func root(home string) string { return filepath.Join(home, "credentials", "workbuddy") }
func process(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	rt, err := channelplugin.RuntimeDir()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, channelplugin.BunPath(rt), args...)
	cmd.Dir = dir
	cmd.Env = channelplugin.RuntimeEnv(rt, dir, os.TempDir())
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func setup(ctx context.Context, dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, name := range []string{"package.json", "bun.lock", "host.mjs"} {
		b, err := plugin.ReadFile("auth/" + name)
		if err != nil {
			return err
		}
		if err = fileio.ReplaceSynced(filepath.Join(dir, name), b); err != nil {
			return err
		}
	}
	cmd, err := process(ctx, dir, "install", "--frozen-lockfile", "--no-env-file", "--ignore-scripts", "--no-progress", "--registry", "https://registry.npmjs.org")
	if err != nil {
		return err
	}
	if err = cmd.Run(); err != nil {
		return errors.New("安装 WorkBuddy 登录插件失败，请检查网络")
	}
	return nil
}

var gate = make(chan struct{}, 1)

type header struct {
	URL    string
	Models []agent.Model
	Status int
	Stream bool
}
type responseBody struct {
	io.Reader
	close func() error
}

func (b responseBody) Close() error { return b.close() }

// Serialize plugin callbacks until the response headers arrive, so a rotated
// credential is persisted before another process reads it.
func invoke(ctx context.Context, home, action, model string, body map[string]json.RawMessage, open func(string) error) ([]agent.Model, *http.Response, error) {
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	dir := root(home)
	if action == "login" {
		if err := setup(ctx, dir); err != nil {
			return nil, nil, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd, err := process(ctx, dir, "--no-install", "--no-env-file", "host.mjs")
	if err != nil {
		cancel()
		return nil, nil, err
	}
	data, err := json.Marshal(map[string]any{"action": action, "model": model, "body": body})
	if err != nil {
		cancel()
		return nil, nil, err
	}
	cmd.Stdin = bytes.NewReader(data)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, nil, err
	}
	closeBody := func() error { cancel(); _ = pipe.Close(); _ = cmd.Wait(); return nil }
	returned := false
	defer func() {
		if !returned {
			_ = closeBody()
		}
	}()
	rd := bufio.NewReader(pipe)
	for {
		line, err := rd.ReadBytes('\n')
		var h header
		if err != nil || json.Unmarshal(line, &h) != nil {
			return nil, nil, errors.New("WorkBuddy 插件调用失败，请检查账号和网络")
		}
		if h.URL != "" {
			link, err := url.Parse(h.URL)
			if action != "login" || open == nil || err != nil || link.Scheme != "https" || link.User != nil || link.Hostname() == "" {
				return nil, nil, errors.New("无效的 WorkBuddy 登录地址")
			}
			if err = open(h.URL); err != nil {
				return nil, nil, err
			}
			open = nil
			continue
		}
		if h.Status == 401 {
			return nil, nil, agent.ErrSignInRequired
		}
		if action != "request" {
			if len(h.Models) == 0 {
				return nil, nil, errors.New("WorkBuddy 未提供可用模型")
			}
			return h.Models, nil, nil
		}
		if h.Status != 200 {
			return nil, nil, fmt.Errorf("WorkBuddy 请求失败（HTTP %d）", h.Status)
		}
		if !h.Stream {
			return nil, nil, errors.New("WorkBuddy 未返回流式响应")
		}
		var stream bool
		_ = json.Unmarshal(body["stream"], &stream)
		if !stream {
			res, err := collectChat(rd)
			return nil, res, err
		}
		media := "text/event-stream"
		returned = true
		return nil, &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {media}}, Body: responseBody{rd, closeBody}}, nil
	}
}

func login(ctx context.Context, _ agent.Command, o agent.Runtime, open func(string) error) ([]agent.Model, error) {
	models, _, err := invoke(ctx, o.Home, "login", "", nil, open)
	return models, err
}
func logout(ctx context.Context, _ agent.Command, o agent.Runtime) error {
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return os.RemoveAll(root(o.Home))
}
func (d *accountDriver) ListModels(ctx context.Context, _ agent.Command, _ string) ([]agent.Model, error) {
	models, _, err := invoke(ctx, d.home, "models", "", nil, nil)
	return models, err
}
func (d *accountDriver) RequestModel(ctx context.Context, _ agent.Command, model, api string, q map[string]json.RawMessage) (*http.Response, error) {
	if api != "chat" {
		return nil, errors.New("WorkBuddy 需要 Chat Completions 接口")
	}
	_, res, err := invoke(ctx, d.home, "request", model, q, nil)
	return res, err
}

// A private account is reachable only via this session's unpredictable URL,
// never through the public model catalog or an unqualified model name.
func privateURL(s *cliagent.Session) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	path := "/" + rand.Text()
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+path+"/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var q map[string]json.RawMessage
		if r.Host != l.Addr().String() || r.Header.Get("Origin") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&q) != nil || q == nil {
			http.Error(w, "invalid request", 400)
			return
		}
		_, res, err := invoke(r.Context(), s.Runtime.Home, "request", s.Room.Model, q, nil)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer res.Body.Close()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		_, _ = io.Copy(w, res.Body)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(l)
	s.Cleanup = func() { srv.Close() }
	s.ModelURL = "http://" + l.Addr().String() + path
	return nil
}
