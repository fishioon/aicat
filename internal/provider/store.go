package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
)

type entry struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	BaseURL  string    `json:"baseUrl"`
	Key      string    `json:"key"`
	Icon     string    `json:"icon,omitempty"`
	Enabled  *[]string `json:"enabled,omitempty"` // Previously saved selections.
	Disabled []string  `json:"disabled,omitempty"`
}

func (e entry) offers(id string) bool {
	return !slices.Contains(e.Disabled, id)
}

type Input struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Key     string `json:"key"`
}

type Provider struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	BaseURL string    `json:"baseUrl"`
	KeyHint string    `json:"keyHint"`
	Icon    string    `json:"icon"`
	Models  ModelList `json:"models"`
	Enabled []string  `json:"enabled"`
	Picked  bool      `json:"picked"`
	Syncing bool      `json:"syncing"`
}

type ChatModel struct {
	Provider     string
	ProviderName string
	Model
}

type Store struct {
	revision   uint64
	mu         sync.RWMutex
	path       string
	modelsPath string
	entries    []entry
	models     map[string]ModelList
	generation map[string]uint64
	syncing    map[string]bool
	client     *http.Client
	changes    kit.Notifier
}

func Open(home string) (*Store, error) {
	s := &Store{
		path:       filepath.Join(home, "providers.json"),
		modelsPath: filepath.Join(home, "provider-models.json"),
		models:     map[string]ModelList{},
		generation: map[string]uint64{},
		syncing:    map[string]bool{},
		client:     &http.Client{Transport: direct, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	var f struct {
		Providers []entry `json:"providers"`
	}
	if err := kit.ReadJSON(s.path, &f); err == nil {
		if err = os.Chmod(s.path, 0600); err != nil {
			return nil, err
		}
		if f.Providers == nil {
			return nil, fmt.Errorf("read %s: providers must be an array", s.path)
		}
		s.entries = f.Providers
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", s.path, err)
	}
	if kit.ReadJSON(s.modelsPath, &s.models) != nil || s.models == nil {
		s.models = map[string]ModelList{}
	}
	for id := range s.models {
		if s.find(id) < 0 {
			delete(s.models, id)
		}
	}
	for i, e := range s.entries {
		if e.Enabled != nil {
			s.entries[i].Disabled = disabledModels(s.models[e.ID].Models, *e.Enabled, nil)
			s.entries[i].Enabled = nil
		}
	}
	return s, nil
}

func disabledModels(models []Model, enabled, previous []string) []string {
	var disabled []string
	for _, id := range previous {
		if !slices.ContainsFunc(models, func(m Model) bool { return m.ID == id }) {
			disabled = append(disabled, id)
		}
	}
	for _, m := range models {
		if !slices.Contains(enabled, m.ID) {
			disabled = append(disabled, m.ID)
		}
	}
	return disabled
}

func (s *Store) OnChange(fn func()) func() { return s.changes.Subscribe(fn) }

func (s *Store) find(id string) int {
	return slices.IndexFunc(s.entries, func(e entry) bool { return e.ID == id })
}

func (s *Store) Name(id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if i := s.find(id); i >= 0 {
		return s.entries[i].Name
	}
	return ""
}

func (s *Store) Snapshot() ([]Provider, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	views := make([]Provider, 0, len(s.entries))
	for _, e := range s.entries {
		hint := e.Key
		if len(hint) > 4 {
			hint = hint[len(hint)-4:]
		}
		list := s.models[e.ID]
		list.Models = slices.Clone(list.Models)
		if list.Models == nil {
			list.Models = []Model{}
		}
		enabled := []string{}
		for i, m := range list.Models {
			list.Models[i].Kind = modelKind(m.ID)
			if e.offers(m.ID) {
				enabled = append(enabled, m.ID)
			}
		}
		views = append(views, Provider{
			ID: e.ID, Name: e.Name, BaseURL: e.BaseURL, KeyHint: hint, Icon: e.Icon,
			Models: list, Enabled: enabled, Picked: len(e.Disabled) > 0, Syncing: s.syncing[e.ID],
		})
	}
	return views, s.revision
}

func (s *Store) Save(ctx context.Context, in Input) (string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 40 {
		return "", errors.New("供应商名称需要填写，且不超过 40 个字符")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if baseURL != "" && !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}
	if err := validateBaseURL(baseURL); err != nil {
		return "", err
	}
	key := strings.TrimSpace(in.Key)
	if strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("API Key 不能包含空白字符")
	}
	defer s.changes.Notify()
	s.mu.Lock()
	e := entry{ID: in.ID, Name: name, BaseURL: baseURL, Key: key}
	var old entry
	if in.ID != "" {
		i := s.find(in.ID)
		if i < 0 {
			s.mu.Unlock()
			return "", fmt.Errorf("供应商 %s 尚未保存", in.ID)
		}
		old = s.entries[i]
		e.Key = cmp.Or(e.Key, old.Key)
		e.Disabled = old.Disabled
		if old.BaseURL == e.BaseURL {
			e.Icon = old.Icon
		}
		if old.BaseURL == e.BaseURL && old.Key == e.Key {
			defer s.mu.Unlock()
			next := slices.Clone(s.entries)
			next[i] = e
			return e.ID, s.saveLocked(next)
		}
	}
	var gen uint64
	if in.ID != "" {
		gen = s.startLocked(in.ID)
	}
	s.mu.Unlock()

	models, source, err := fetchModels(ctx, s.client, e.BaseURL, e.Key)
	if err == nil {
		e.Icon = cmp.Or(fetchIcon(ctx, e.BaseURL), e.Icon)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if in.ID != "" {
		if s.generation[in.ID] != gen {
			return "", fmt.Errorf("供应商 %s 在保存期间被修改或移除，请重新保存", in.ID)
		}
		delete(s.syncing, in.ID)
	}
	if err != nil {
		return "", saveError(err)
	}
	if old.BaseURL != e.BaseURL {
		e.Disabled = nil
	}
	next := slices.Clone(s.entries)
	if in.ID == "" {
		e.ID = s.newIDLocked(name, e.BaseURL)
		next = append(next, e)
	} else {
		next[s.find(in.ID)] = e
	}
	if err := s.saveLocked(next); err != nil {
		return "", err
	}
	lists := maps.Clone(s.models)
	lists[e.ID] = ModelList{Models: models, SyncedAt: time.Now(), Source: source}
	if err := s.saveModelsLocked(lists); err != nil {
		slog.Warn("save provider model cache failed", "provider", e.ID, "err", err)
	}
	return e.ID, nil
}

func saveError(err error) error {
	why := "这个地址没有模型列表（/models），aicat 只接入能列出模型的供应商。请检查接口地址"
	switch errorKind(err) {
	case "auth":
		why = "供应商拒绝了这把密钥，请确认密钥是这家供应商签发的"
	case "network":
		why = "连不上供应商，请检查接口地址和网络"
	}
	return fmt.Errorf("没有保存：%s。%s", why, err.Error())
}

func (s *Store) SetEnabled(id string, models []string) error {
	enabled := []string{}
	for _, m := range models {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(enabled, m) {
			enabled = append(enabled, m)
		}
	}
	defer s.changes.Notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return fmt.Errorf("供应商 %s 尚未保存", id)
	}
	next := slices.Clone(s.entries)
	next[i].Disabled = disabledModels(s.models[id].Models, enabled, next[i].Disabled)
	return s.saveLocked(next)
}

func (s *Store) newIDLocked(from, baseURL string) string {
	id := slug(from)
	if id == "" {
		if u, _ := url.Parse(baseURL); u != nil && net.ParseIP(u.Hostname()) == nil {
			labels := strings.Split(u.Hostname(), ".")
			if len(labels) > 1 {
				labels = labels[:len(labels)-1]
			}
			for len(labels) > 1 && (labels[0] == "api" || labels[0] == "www") {
				labels = labels[1:]
			}
			id = slug(strings.Join(labels, "-"))
		}
	}
	base := cmp.Or(id, "custom")
	id = base
	for n := 2; s.find(id) >= 0; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func slug(from string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(from) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *Store) Delete(id string) error {
	defer s.changes.Notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return nil
	}
	if err := s.saveLocked(slices.Delete(slices.Clone(s.entries), i, i+1)); err != nil {
		return err
	}
	if _, ok := s.models[id]; ok {
		next := maps.Clone(s.models)
		delete(next, id)
		if err := s.saveModelsLocked(next); err != nil {
			slog.Warn("remove provider model cache failed", "err", err)
		}
	}
	s.generation[id]++
	delete(s.syncing, id)
	return nil
}

func (s *Store) Sync(ctx context.Context, id string) error {
	s.mu.Lock()
	if s.find(id) < 0 {
		s.mu.Unlock()
		return fmt.Errorf("供应商 %s 尚未保存", id)
	}
	gen := s.startLocked(id)
	s.mu.Unlock()
	s.changes.Notify()
	err := s.sync(ctx, id, gen)
	s.changes.Notify()
	return err
}

func (s *Store) startLocked(id string) uint64 {
	s.generation[id]++
	s.syncing[id] = true
	return s.generation[id]
}

func (s *Store) sync(ctx context.Context, id string, gen uint64) error {
	s.mu.RLock()
	var e entry
	if i := s.find(id); i >= 0 {
		e = s.entries[i]
	}
	s.mu.RUnlock()
	models, source, err := fetchModels(ctx, s.client, e.BaseURL, e.Key)
	image := ""
	if err == nil {
		image = fetchIcon(ctx, e.BaseURL)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.generation[id] != gen {
		return err
	}
	delete(s.syncing, id)
	list := s.models[id]
	if err != nil {
		list.Error, list.ErrorKind = err.Error(), errorKind(err)
	} else {
		list = ModelList{Models: models, SyncedAt: time.Now(), Source: source}
		if image != "" && image != e.Icon {
			fixed := slices.Clone(s.entries)
			fixed[s.find(id)].Icon = image
			if saveErr := s.saveLocked(fixed); saveErr != nil {
				slog.Warn("save provider icon failed", "provider", id, "err", saveErr)
			}
		}
	}
	next := maps.Clone(s.models)
	next[id] = list
	if saveErr := s.saveModelsLocked(next); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

func (s *Store) ChatModels(api string) []ChatModel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []ChatModel
	for _, e := range s.entries {
		for _, m := range s.models[e.ID].Models {
			if e.offers(m.ID) && modelKind(m.ID) == "chat" && (len(m.APIs) == 0 || slices.Contains(m.APIs, api)) {
				out = append(out, ChatModel{Provider: e.ID, ProviderName: e.Name, Model: m})
			}
		}
	}
	return out
}

func (s *Store) saveLocked(next []entry) error {
	if next == nil {
		next = []entry{}
	}
	if err := writeJSONFile(s.path, struct {
		Providers []entry `json:"providers"`
	}{Providers: next}); err != nil {
		return err
	}
	s.entries = next
	s.revision++
	return nil
}

func (s *Store) saveModelsLocked(next map[string]ModelList) error {
	if err := writeJSONFile(s.modelsPath, next); err != nil {
		return err
	}
	s.models = next
	s.revision++
	return nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fileio.ReplaceSynced(path, append(data, '\n'))
}

func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("接口地址需要是完整的 URL，例如 https://api.example.com/v1")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("接口地址需要使用 https；http 只允许本机地址")
}

func (s *Store) resolve(model string) (entry, string, error) {
	if model == "" {
		return entry{}, "", errors.New("请求里没有 model；aicat 按 model 选择供应商，写作“供应商 ID/模型”")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id, name, ok := strings.Cut(model, "/"); ok && name != "" {
		if i := s.find(id); i >= 0 {
			return s.entries[i], name, nil
		}
	}
	var found []entry
	for _, e := range s.entries {
		if modelKind(model) == "chat" && e.offers(model) && slices.ContainsFunc(s.models[e.ID].Models, func(m Model) bool { return m.ID == model }) {
			found = append(found, e)
		}
	}
	switch len(found) {
	case 1:
		return found[0], model, nil
	case 0:
		return entry{}, "", fmt.Errorf("没有供应商提供模型 %s。模型写作“供应商 ID/模型”，或先在 aicat 的“接入供应商”里接入并同步模型列表", model)
	}
	names := make([]string, len(found))
	for i, e := range found {
		names[i] = e.ID + "/" + model
	}
	return entry{}, "", fmt.Errorf("有多个供应商提供模型 %s，请写明供应商：%s", model, strings.Join(names, "、"))
}

type listed struct {
	ID, Name, Provider string
}

func (s *Store) catalog() []listed {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []listed{}
	for _, e := range s.entries {
		for _, m := range s.models[e.ID].Models {
			if e.offers(m.ID) && modelKind(m.ID) == "chat" {
				out = append(out, listed{ID: e.ID + "/" + m.ID, Name: cmp.Or(m.Name, m.ID), Provider: e.ID})
			}
		}
	}
	return out
}
