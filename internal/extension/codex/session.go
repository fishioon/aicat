package codex

import (
	"context"

	"github.com/fishioon/aicat/internal/agent"
)

type codexSession struct {
	runner *codexRunner
	id     string
	model  string
}

func (r *codexRunner) Open(ctx context.Context, cli agent.Command, room agent.RoomSession, previous agent.Resume) (agent.Session, string, error) {
	headers := map[string]any{}
	if room.Token != "" {
		headers["mcp_servers.aicat.http_headers.Authorization"] = "Bearer " + room.Token
	}
	if roomID := room.Headers["X-Aicat-Room"]; roomID != "" {
		headers["mcp_servers.aicat.http_headers.X-Aicat-Room"] = roomID
	}
	if room.SSHDir != "" {
		headers["permissions.aicat-room.filesystem"] = roomFilesystem(r.options, room.SSHDir)
		headers["allow_login_shell"] = false
		headers["shell_environment_policy.set"] = map[string]string{"PATH": room.SSHDir + ":/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin"}
	}
	id, err := r.thread(ctx, cli, previous.ThreadID, room, headers)
	if err != nil {
		return nil, "", err
	}
	resumed := previous.ThreadID != "" && id == previous.ThreadID
	if (resumed && previous.ContextChanged) || (!resumed && len(room.Context) > 0) {
		if err = r.injectContext(ctx, id, room.ContextInput()); err != nil {
			return nil, "", err
		}
	}
	return &codexSession{runner: r, id: id, model: room.Model}, id, nil
}

func (s *codexSession) Turn(ctx context.Context, taskID, prompt string, started chan<- struct{}) error {
	return s.runner.TurnWithModel(ctx, s.id, taskID, prompt, s.model, started)
}
func (s *codexSession) Steer(ctx context.Context, prompt string) error {
	return s.runner.Steer(ctx, s.id, prompt)
}
func (s *codexSession) Close() {}
