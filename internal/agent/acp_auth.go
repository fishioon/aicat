package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
)

var ErrACPLogin = errors.New("请在扩展详情中登录 Agent 账号")

func acpError(err error) error {
	var rpc *kit.RPCError
	if errors.As(err, &rpc) && rpc.Code == -32000 {
		return ErrACPLogin
	}
	return err
}

type ACPMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Revision    string `json:"revision"`
}

type ACPAuth struct {
	State      string      `json:"state"`
	Methods    []ACPMethod `json:"methods"`
	Accounts   []string    `json:"accounts,omitempty"`
	Logout     bool        `json:"logout"`
	ModelError string      `json:"modelError,omitempty"`
}

func authMethods(info transport.ACPInfo) []ACPMethod {
	methods := []ACPMethod{}
	counts := map[string]int{}
	for _, m := range info.AuthMethods {
		counts[m.ID]++
	}
	for _, m := range info.AuthMethods {
		if m.ID == "" || m.Name == "" || counts[m.ID] != 1 || (m.Type != "" && m.Type != "agent") {
			continue
		}
		methods = append(methods, ACPMethod{ID: m.ID, Name: m.Name, Description: m.Description, Revision: shaHex(m)})
	}
	return methods
}

// Use the managed profile, never a Room workspace, its token or the gateway.
func authCommand(ctx context.Context, cmd Command, home string, interactive bool) *exec.Cmd {
	p := exec.CommandContext(ctx, cmd.Command, cmd.Args...)
	p.Dir = home
	search := filepath.Dir(cmd.Command)
	if interactive && runtime.GOOS != "windows" {
		search += string(os.PathListSeparator) + "/usr/bin:/bin"
	}
	p.Env = cmd.ACP.Environment(search, home, os.TempDir())
	cmd.ConfigureNetwork(p)
	return p
}

// Each invocation owns one process. A successful login is checked in a fresh process.
func (r *Runner) runACPAuth(ctx context.Context, cmd Command, home, action, revision string, out *ACPAuth) error {
	c, err := transport.Start(authCommand(ctx, cmd, home, action == "login"), "2.0")
	if err != nil {
		return err
	}
	defer c.Stop()
	updates := make(chan json.RawMessage, 1)
	go handleACPRequests(c, updates)
	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	info, err := c.InitializeACP(initCtx, true)
	cancel()
	if err != nil {
		return err
	}
	out.Methods = authMethods(info)
	out.Logout = info.AgentCapabilities.Auth.Logout != nil
	if action != "status" {
		var methodID string
		if action == "login" {
			i := slices.IndexFunc(out.Methods, func(m ACPMethod) bool { return m.Revision == revision })
			if i < 0 {
				return errors.New("登录方式已变更，请刷新后重试")
			}
			methodID = out.Methods[i].ID
		} else if !out.Logout {
			return errors.New("该 Agent 不支持通过 ACP 退出登录")
		}
		// A cancelled login can still have written credentials.
		if err := config.ChangeACPProfile(r.options.Home, cmd.AgentID, nil); err != nil {
			return err
		}
		r.Reload(cmd.AgentID)
		if action == "login" {
			_, err = c.Request(ctx, "authenticate", map[string]string{"methodId": methodID})
			return acpError(err)
		}
		if _, err = c.Request(ctx, "logout", struct{}{}); err != nil {
			return err
		}
		out.State = "unauthenticated"
	}
	if info.AgentCapabilities.Auth.Status == nil {
		return nil
	}
	return readACPStatus(ctx, c, updates, out)
}

func readACPStatus(ctx context.Context, c *transport.Client, updates <-chan json.RawMessage, out *ACPAuth) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Ignore an initial or pre-logout snapshot. The query may return
	// unknown immediately and complete with auth/status_update.
	select {
	case <-updates:
	default:
	}
	raw, err := c.Request(ctx, "auth/status", struct{}{})
	if err != nil {
		return err
	}
	for {
		var status struct {
			State    string
			Accounts []struct {
				Label  string
				Active bool
			}
		}
		if json.Unmarshal(raw, &status) != nil {
			return errors.New("Agent 返回了无效的账号状态")
		}
		switch status.State {
		case "authenticated", "unauthenticated", "not_required":
			out.State = status.State
		default:
			out.State = "unknown"
			select {
			case <-ctx.Done():
				return nil
			case <-c.Done:
				return nil
			case raw = <-updates:
				continue
			}
		}
		for _, a := range status.Accounts {
			if a.Active && a.Label != "" {
				out.Accounts = append(out.Accounts, a.Label)
			}
		}
		return nil
	}
}

// Model source and login changes are exclusive with live turns and discovery.
func (r *Runner) SetACPSource(id string, gateway bool) error {
	release, err := r.beginChange(id)
	if err != nil {
		return err
	}
	defer release()
	cmd, err := r.resolveCommand(id)
	if err != nil {
		return err
	}
	if cmd.ACP == nil || cmd.ACP.NativeOnly {
		return errors.New("该扩展不支持切换 ACP 模型来源")
	}
	if gateway == (cmd.ModelAPI != "") {
		return nil
	}
	api := ""
	if gateway {
		api = "chat"
	}
	if err = os.MkdirAll(cmd.ACP.Home(r.options.Home, id, api), 0700); err != nil {
		return err
	}
	if err = config.ChangeACPProfile(r.options.Home, id, &gateway); err != nil {
		return err
	}
	r.Reload(id)
	return nil
}

func (r *Runner) ACPAccount(ctx context.Context, id, action, revision string) (out ACPAuth, err error) {
	out.State = "unknown"
	var release func()
	switch action {
	case "status":
		release = r.acquire(id)
		if release == nil {
			return out, errChanging
		}
	case "login", "logout":
		release, err = r.beginChange(id)
		if err != nil {
			return out, err
		}
	default:
		return out, errors.New("无效的 ACP 账号操作")
	}
	defer release()
	cmd, err := r.resolveCommand(id)
	if err != nil {
		return out, err
	}
	if cmd.ACP == nil || cmd.ModelAPI != "" {
		return out, errors.New("请先选择 Agent 自有账号")
	}
	home := cmd.ACP.Home(r.options.Home, id, "")
	if err = os.MkdirAll(home, 0700); err != nil {
		return out, err
	}
	if err = r.runACPAuth(ctx, cmd, home, action, revision, &out); err != nil {
		return out, err
	}
	if action == "login" {
		if err = r.runACPAuth(ctx, cmd, home, "status", "", &out); err != nil {
			return out, err
		}
	}
	if out.State == "unauthenticated" || action == "logout" {
		r.rememberModels(id, nil)
		if action == "login" {
			return out, ErrACPLogin
		}
		return out, nil
	}
	if action == "login" || out.State == "authenticated" || out.State == "not_required" {
		models, e := r.listModels(ctx, id, cmd, r.options.Home)
		if errors.Is(e, ErrACPLogin) {
			out.State = "unauthenticated"
		} else if e != nil {
			out.ModelError = e.Error()
		}
		r.rememberModels(id, models)
	}
	return out, nil
}
