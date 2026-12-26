package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	"github.com/fishioon/aicat/internal/provider"
)

type accountGateway interface {
	RequestModel(context.Context, Command, string, string, map[string]json.RawMessage) (*http.Response, error)
}

// The provider scope of the owning Agent only limits its own Rooms.
func (r *Runner) SharedModels(api string) []provider.ChatModel {
	if r.options.Home == "" {
		return nil
	}
	cfg, err := config.Load(r.options.Home)
	if err != nil {
		return nil
	}
	var out []provider.ChatModel
	for _, p := range agentcatalog.Packages() {
		s := cfg.Extensions[p.ID]
		if s.AccountSession == "" || !s.AccountShared || len(p.ProviderAPIs) == 0 || (api != "" && !slices.Contains(p.ProviderAPIs, api)) {
			continue
		}
		models, _ := r.Discovered(p.ID)
		for _, m := range models {
			if s.AccountEnabled != nil && !slices.Contains(*s.AccountEnabled, m.Model) {
				continue
			}
			out = append(out, provider.ChatModel{Provider: p.ProviderID, ProviderName: p.ProviderName, Model: provider.Model{ID: m.Model, Name: cmp.Or(m.DisplayName, m.Model), APIs: p.ProviderAPIs}})
		}
	}
	return out
}

func (r *Runner) RequestShared(ctx context.Context, id, model, api string, q map[string]json.RawMessage) (*http.Response, error) {
	for _, p := range agentcatalog.Packages() {
		if p.ProviderID != id || !slices.Contains(p.ProviderAPIs, api) {
			continue
		}
		release := r.acquire(p.ID)
		if release == nil {
			return nil, errChanging
		}
		defer release()
		cmd, err := resolveCommand(r.options.Home, p.ID)
		if err != nil {
			return nil, provider.ErrAccountUnavailable
		}
		if !slices.ContainsFunc(r.SharedModels(api), func(m provider.ChatModel) bool { return m.Provider == id && m.ID == model }) {
			break
		}
		cmd.ModelAPI = ""
		cmd.AccountSession = cmd.Settings.AccountSession
		driver, _, err := r.driver(p.ID, cmd)
		if err != nil {
			return nil, err
		}
		gateway, ok := driver.(accountGateway)
		if !ok {
			break
		}
		res, err := gateway.RequestModel(ctx, cmd, model, api, q)
		if errors.Is(err, ErrSignInRequired) {
			r.rememberModels(p.ID, nil)
		}
		return res, err
	}
	return nil, provider.ErrAccountUnavailable
}
