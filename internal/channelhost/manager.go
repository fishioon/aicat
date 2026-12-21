package channelhost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
)

type Process struct {
	Endpoint string
	Token    string

	cmd    *exec.Cmd
	runDir string
	done   chan struct{}
	once   sync.Once
}

func randomToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func Start(ctx context.Context, home, id string, plugin channelplugin.Resolved, extraEnv map[string]string) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rtDir, err := channelplugin.RuntimeDir()
	if err != nil {
		return nil, err
	}
	bun := channelplugin.BunPath(rtDir)
	if _, err := os.Stat(bun); err != nil {
		return nil, errors.New("应用渠道运行资源不完整，请重新构建或修复应用")
	}
	stateDir := filepath.Join(home, "state", id)
	tmpDir := filepath.Join(stateDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return nil, err
	}
	runDir, err := os.MkdirTemp("", "aicat-channel-")
	if err != nil {
		return nil, err
	}
	portFile := filepath.Join(runDir, "endpoint")
	token := randomToken()

	env := channelplugin.RuntimeEnv(rtDir, stateDir, tmpDir)
	env = append(env,
		"AICAT_STATE_DIR="+stateDir,
		"AICAT_TOKEN="+token,
		"AICAT_PORT_FILE="+portFile,
	)
	if userHome, err := os.UserHomeDir(); err == nil && userHome != "" {
		env = append(env, "AICAT_USER_HOME="+userHome)
	}
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}

	cmd := exec.Command(bun, "run", plugin.Entry)
	configureHostProcess(cmd)
	cmd.Dir = filepath.Dir(plugin.Entry)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(runDir)
		return nil, errors.New("应用内置 Bun 无法启动，请修复应用")
	}

	p := &Process{
		Token:  token,
		cmd:    cmd,
		runDir: runDir,
		done:   make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()

	endpoint, err := waitEndpoint(ctx, portFile, p.done)
	if err != nil {
		p.Close()
		return nil, err
	}
	p.Endpoint = endpoint
	return p, nil
}

func waitEndpoint(ctx context.Context, portFile string, done <-chan struct{}) (string, error) {
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		if raw, err := os.ReadFile(portFile); err == nil {
			endpoint := strings.TrimSpace(string(raw))
			if endpoint != "" {
				parsed, err := url.Parse(endpoint)
				if err == nil && parsed.Scheme == "http" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost") && parsed.Port() != "" {
					return endpoint, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-done:
			return "", errors.New("渠道进程提前退出")
		case <-deadline.C:
			return "", errors.New("渠道启动超时，未报告监听地址")
		case <-ticker.C:
		}
	}
}

func (p *Process) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *Process) Done() <-chan struct{} {
	return p.done
}

func (p *Process) Close() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
		}
		if p.runDir != "" {
			_ = os.RemoveAll(p.runDir)
		}
	})
}
