package extension

import (
	"context"
	"errors"
	"os/exec"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func (h *Host) CheckCodex(ctx context.Context, binary string, readVersion bool) agent.CodexRuntime {
	cli := agent.ResolveCodex(ctx, h.home, binary, readVersion)
	if ctx.Err() == nil {
		if prev := h.checkedCodex.Swap(&cli); prev == nil || *prev != cli {
			h.notifyChange()
		}
	}
	return cli
}

// Snapshot must not launch an executable. Probe compatibility on demand.
func (h *Host) agentState(it *Item, ext Extension, d channelplugin.Status, cfg config.MessageExecution) State {
	st := State{Extension: ext, Installed: d.Installed, InstalledVersion: d.InstalledVersion, PackagePresent: d.Present, Operation: h.plugins.Operation(it.ID), RuntimeSource: "managed"}
	if it.ID == config.DefaultMessageAgent {
		path, err := exec.LookPath("codex")
		checked := h.checkedCodex.Load()
		switch {
		case cfg.CodexBinary != "":
			path, err = exec.LookPath(cfg.CodexBinary)
			st.RuntimeSource, st.Installed = "configured", err == nil
		case err == nil && (checked == nil || checked.Source == "system"):
			st.RuntimeSource, st.Installed = "system", true
		}
		if st.RuntimeSource != "managed" {
			st.InstalledVersion = ""
			if checked != nil && checked.Source == st.RuntimeSource && checked.Path == path {
				st.InstalledVersion = checked.Version
			}
		}
	}
	st.Ready = st.Installed
	st.UpdateAvailable = st.Installed && st.RuntimeSource == "managed"
	return st
}

func (h *Host) checkAgentPackage(ctx context.Context, id, action string) error {
	if id != config.DefaultMessageAgent {
		return nil
	}
	if action == "uninstall" {
		if !h.plugins.Statuses()[id].Present {
			return errors.New("只能卸载由 aicat 管理的 Agent")
		}
		return nil
	}
	cfg, err := config.Load(h.home)
	if err != nil {
		return err
	}
	cli := h.CheckCodex(ctx, cfg.MessageExecution.CodexBinary, false)
	if cli.Source != "managed" {
		return errors.New("请通过原安装渠道管理 Codex")
	}
	return nil
}
