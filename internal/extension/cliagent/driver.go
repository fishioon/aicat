// Package cliagent runs a trusted headless CLI with per-thread settings.
// The only MCP connection configured here carries the current Room's grant.
package cliagent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/fileio"
)

type Adapter interface {
	Configure(*Session) error
	Result([]byte) (string, error)
}
type driver struct {
	runtime agent.Runtime
	adapter Adapter
}

func Definition(a Adapter) agent.Definition {
	return agent.Definition{New: func(o agent.Runtime) agent.Driver { return &driver{o, a} }}
}
func (d *driver) Close() {}

type Session struct {
	Room                        agent.RoomSession
	Runtime                     agent.Runtime
	Home, Dir, ModelURL, Resume string
	Command                     agent.Command
	Env, Args                   []string
	Input                       func(string) string
	Cleanup                     func()
	adapter                     Adapter
	files                       []string
}

var threadID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (d *driver) Open(ctx context.Context, cmd agent.Command, room agent.RoomSession, previous agent.Resume) (agent.Session, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if room.Model == "" || d.runtime.ModelBaseURL == "" || room.Token == "" || d.runtime.MCPURL == "" {
		return nil, "", errors.New("缺少模型或会话授权")
	}
	id := previous.ThreadID
	if id == "" {
		id = rand.Text()
	}
	if !threadID.MatchString(id) {
		return nil, "", errors.New("无效的会话 ID")
	}
	base := filepath.Join(d.runtime.Home, "agent-sessions", room.Agent, id)
	s := &Session{Room: room, Runtime: d.runtime, Command: cmd, Home: filepath.Join(base, "home"), Dir: filepath.Join(base, "room"), ModelURL: d.runtime.ModelBaseURL, adapter: d.adapter}
	for _, p := range []string{s.Home, s.Dir, filepath.Join(s.Home, "tmp")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			return nil, "", err
		}
	}
	s.Env = channelplugin.RuntimeEnv(os.Getenv("PATH"), s.Home, filepath.Join(s.Home, "tmp"))
	if raw, err := os.ReadFile(filepath.Join(s.Home, "resume")); err == nil && threadID.Match(raw) {
		s.Resume = string(raw)
	}
	if err := d.adapter.Configure(s); err != nil {
		s.Close()
		return nil, "", err
	}
	return s, id, nil
}

func (s *Session) Config(name string, v any) (string, error) {
	path := filepath.Join(s.Home, name)
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err = fileio.ReplaceSynced(path, b); err != nil {
		return "", err
	}
	s.files = append(s.files, path)
	return path, nil
}
func (s *Session) MCP(agy bool) any {
	server := map[string]any{"headers": map[string]string{"Authorization": "Bearer " + s.Room.Token, "X-Aicat-Room": s.Room.Headers["X-Aicat-Room"]}}
	if agy {
		server["serverUrl"] = s.Runtime.MCPURL
	} else {
		server["type"] = "http"
		server["url"] = s.Runtime.MCPURL
	}
	return map[string]any{"mcpServers": map[string]any{"aicat": server}}
}
func (s *Session) PrintArgs(model, format, allowed string) error {
	file, err := s.Config("mcp.json", s.MCP(false))
	if err != nil {
		return err
	}
	s.Args = append(s.Args, "--model", model, "--strict-mcp-config", "--mcp-config", file, "--tools", "", "--allowedTools", allowed, "--permission-mode", "dontAsk", "--output-format", format)
	if s.Resume != "" {
		s.Args = append(s.Args, "--resume", s.Resume)
	}
	s.Args = append(s.Args, "-p")
	return nil
}
func PrintResult(data []byte) (string, error) {
	var msg struct {
		ID      string `json:"session_id"`
		Failed  bool   `json:"is_error"`
		Subtype string
	}
	if json.Unmarshal(data, &msg) != nil || msg.Failed || msg.Subtype != "success" {
		return "", errors.New("命令行未返回成功结果，请检查模型和账号")
	}
	return msg.ID, nil
}

func (s *Session) Turn(ctx context.Context, _ string, prompt string, _ chan<- struct{}) error {
	text := s.Room.Instructions() + "\n\n" + s.Room.ContextInput() + "\n\n" + prompt
	cmd := exec.CommandContext(ctx, s.Command.Command, append(s.Command.Args, s.Args...)...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	if s.Input != nil {
		text = s.Input(text)
	}
	cmd.Stdin = strings.NewReader(text)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %s 执行失败 (%v)", agent.ErrUnknown, s.Room.Agent, err)
	}
	next, err := s.adapter.Result(out)
	if err != nil || !threadID.MatchString(next) {
		return fmt.Errorf("%w: %s 未返回有效的会话结果", agent.ErrUnknown, s.Room.Agent)
	}
	s.Resume = next
	return fileio.ReplaceSynced(filepath.Join(s.Home, "resume"), []byte(next))
}
func (s *Session) Close() {
	if s.Cleanup != nil {
		s.Cleanup()
	}
	for _, p := range s.files {
		_ = os.Remove(p)
	}
}
