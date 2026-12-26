package codex

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/extension/codex/spec"
	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/provider"
)

type level struct {
	Effort      string `json:"effort"`
	Description string `json:"description"`
}

type entry struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Messages    struct {
		Instructions string `json:"instructions_template"`
	} `json:"model_messages"`
	DefaultEffort *string `json:"default_reasoning_level"`
	Efforts       []level `json:"supported_reasoning_levels"`
	Shell         string  `json:"shell_type"`
	Visibility    string  `json:"visibility"`
	InAPI         bool    `json:"supported_in_api"`
	Priority      int     `json:"priority"`
	Verbosity     bool    `json:"support_verbosity"`
	ApplyPatch    string  `json:"apply_patch_tool_type"`
	Truncation    struct {
		Mode  string `json:"mode"`
		Limit int    `json:"limit"`
	} `json:"truncation_policy"`
	Tools             []string `json:"experimental_supported_tools"`
	MultiAgentVersion string   `json:"multi_agent_version,omitempty"`
	Modalities        []string `json:"input_modalities"`
	Context           *int     `json:"context_window,omitempty"`
}

func roomEntries(models []provider.ChatModel, role string) []entry {
	out := make([]entry, len(models))
	labels := agent.ProviderModels(models)
	for i, m := range models {
		name := cmp.Or(m.Name, m.ID)
		e := entry{
			Slug: labels[i].Model, DisplayName: labels[i].DisplayName, Description: name + " (" + m.ProviderName + ") via aicat",
			Efforts: []level{}, Shell: "unified_exec", Visibility: "list", InAPI: true,
			Priority: i + 1, ApplyPatch: "freeform", Tools: []string{}, Modalities: []string{"text"},
		}
		e.Messages.Instructions = role
		// Room follow-ups use non-interrupting messages to running subagents.
		e.MultiAgentVersion = "v2"
		e.Truncation.Mode, e.Truncation.Limit = "tokens", 10000
		// Keep view_image available unless the provider explicitly excludes images.
		if m.Images == nil || *m.Images {
			e.Modalities = append(e.Modalities, "image")
		}
		if c := m.Context; c > 0 {
			e.Context = &c
		}
		for _, effort := range m.Efforts {
			if effort != "" && !slices.ContainsFunc(e.Efforts, func(l level) bool { return l.Effort == effort }) {
				e.Efforts = append(e.Efforts, level{Effort: effort, Description: effort})
			}
		}
		if len(e.Efforts) > 0 {
			d := e.Efforts[0].Effort
			for _, want := range []string{"medium", "high"} {
				if slices.ContainsFunc(e.Efforts, func(l level) bool { return l.Effort == want }) {
					d = want
					break
				}
			}
			e.DefaultEffort = &d
		}
		out[i] = e
	}
	return out
}

// cacheRoomModels supplies the local model catalog to Room app-servers.
func cacheRoomModels(providers *provider.Store, path, role, providerID string) func() {
	var mu sync.Mutex
	refresh := func() {
		// Take the snapshot inside the lock so concurrent saves cannot publish an older list last.
		mu.Lock()
		defer mu.Unlock()
		models := providers.ChatModels(spec.ModelAPI)
		if providerID != "" {
			models = slices.DeleteFunc(models, func(m provider.ChatModel) bool { return m.Provider != providerID })
		}
		if err := writeRoomModels(path, roomEntries(models, role)); err != nil {
			slog.Warn("write Room Codex model catalog failed", "path", path, "err", err)
		}
	}
	stop := providers.OnChange(refresh)
	refresh()
	return stop
}

func writeRoomModels(path string, models []entry) error {
	data, err := json.Marshal(struct {
		Models []entry `json:"models"`
	}{models})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return fileio.ReplaceCache(path, data)
}
