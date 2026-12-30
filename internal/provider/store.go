package provider

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/pricing"
)

type entry struct {
	config.Provider
	Key string
}

type Credential struct {
	BaseURL string `json:"baseUrl"`
	Key     string `json:"key"`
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
	home       string
	entries    []entry
	models     map[string]ModelState
	generation map[string]uint64
	syncing    map[string]bool
	client     *http.Client
	changes    kit.Notifier
}

func Open(home string) (*Store, error) {
	s := &Store{
		home:       home,
		models:     map[string]ModelState{},
		generation: map[string]uint64{},
		syncing:    map[string]bool{},
		client:     &http.Client{Transport: direct, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	var keys map[string]Credential
	path := layout.ProviderKeys(home)
	if err := kit.ReadJSON(path, &keys); err == nil {
		if err = os.Chmod(path, 0600); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	for _, p := range cfg.Providers {
		if p.ID == "" || strings.Contains(p.ID, "/") || s.find(p.ID) >= 0 || validateBaseURL(p.BaseURL) != nil {
			return nil, fmt.Errorf("无效的供应商配置 %q", p.ID)
		}
		e := entry{Provider: p}
		if p.Credential != "" {
			k := keys[p.Credential]
			if k.BaseURL != p.BaseURL || k.Key == "" {
				return nil, fmt.Errorf("供应商 %s 缺少凭据或接口地址与凭据不匹配", p.ID)
			}
			e.Key = k.Key
		}
		s.entries = append(s.entries, e)
	}
	if err := kit.ReadJSON(layout.Models(home), &s.models); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", layout.Models(home), err)
	}
	if s.models == nil {
		s.models = map[string]ModelState{}
	}
	for id := range s.models {
		if s.find(id) < 0 {
			delete(s.models, id)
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

func (s *Store) PriceSources() (map[string]pricing.Source, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sources := make(map[string]pricing.Source, len(s.entries))
	for _, e := range s.entries {
		src := pricing.Source{BaseURL: e.BaseURL, Listed: map[string]pricing.Price{}}
		for _, m := range s.models[e.ID].Models {
			if m.Price != nil {
				src.Listed[m.ID] = *m.Price
			}
		}
		sources[e.ID] = src
	}
	return sources, s.revision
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
			ID: e.ID, Name: e.Name, BaseURL: e.BaseURL, KeyHint: hint, Icon: list.Icon,
			Models: list.ModelList, Enabled: enabled, Picked: len(e.Disabled) > 0, Syncing: s.syncing[e.ID],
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
	e := entry{Provider: config.Provider{ID: in.ID, Name: name, BaseURL: baseURL}, Key: key}
	var icon string
	var old entry
	if in.ID != "" {
		i := s.find(in.ID)
		if i < 0 {
			s.mu.Unlock()
			return "", fmt.Errorf("供应商 %s 尚未保存", in.ID)
		}
		old = s.entries[i]
		if old.BaseURL != e.BaseURL && old.Key != "" && key == "" {
			s.mu.Unlock()
			return "", errors.New("更改接口地址后，请重新输入 API Key")
		}
		e.Key = cmp.Or(e.Key, old.Key)
		e.Disabled = old.Disabled
		if old.BaseURL == e.BaseURL {
			icon = s.models[in.ID].Icon
		}
		if old.BaseURL == e.BaseURL && old.Key == e.Key {
			e.Credential = old.Credential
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
		icon = cmp.Or(fetchIcon(ctx, e.BaseURL), icon)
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
	lists[e.ID] = ModelState{Icon: icon, ModelList: ModelList{Models: models, SyncedAt: time.Now(), Source: source}}
	if err := s.saveModelsLocked(lists); err != nil {
		slog.Warn("save provider model state failed", "provider", e.ID, "err", err)
	}
	return e.ID, nil
}

func saveError(err error) error {
	why := "没有保存。这个地址没有模型列表，请检查接口地址。"
	switch errorKind(err) {
	case "auth":
		why = "没有保存。供应商拒绝了这把密钥，请检查 API Key。"
	case "network":
		why = "没有保存。连不上供应商，请检查接口地址和网络。"
	}
	return fmt.Errorf("%s\n%w", why, err)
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
			slog.Warn("remove provider model state failed", "err", err)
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
		list.Icon = cmp.Or(image, list.Icon)
		list.ModelList = ModelList{Models: models, SyncedAt: time.Now(), Source: source}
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

func credentials(entries []entry) map[string]Credential {
	keys := map[string]Credential{}
	for _, e := range entries {
		if e.Credential != "" {
			keys[e.Credential] = Credential{BaseURL: e.BaseURL, Key: e.Key}
		}
	}
	return keys
}

// Publish new credentials before their references. Keep old references valid until YAML commits.
func (s *Store) saveLocked(next []entry) error {
	providers := make([]config.Provider, len(next))
	for i := range next {
		if next[i].Key != "" && next[i].Credential == "" {
			next[i].Credential = rand.Text()
		}
		providers[i] = next[i].Provider
	}
	old, keys := credentials(s.entries), credentials(next)
	both := maps.Clone(old)
	maps.Copy(both, keys)
	path := layout.ProviderKeys(s.home)
	if len(both) > len(old) {
		if err := os.MkdirAll(layout.Credentials(s.home), 0700); err != nil {
			return err
		}
		if err := fileio.WriteJSONAtomic(path, both); err != nil {
			return err
		}
	}
	if err := config.SetProviders(s.home, providers); err != nil {
		if len(both) > len(old) {
			err = errors.Join(err, fileio.WriteJSONAtomic(path, old))
		}
		return err
	}
	s.entries = next
	s.revision++
	if len(both) > len(keys) {
		// The YAML rename must be durable before withdrawing its previous credentials.
		if err := fileio.SyncDir(s.home); err != nil {
			return err
		}
		if err := fileio.WriteJSONAtomic(path, keys); err != nil {
			return fmt.Errorf("供应商已更新，清理旧凭据失败: %w", err)
		}
	}
	return nil
}

func (s *Store) saveModelsLocked(next map[string]ModelState) error {
	if err := os.MkdirAll(layout.State(s.home), 0700); err != nil {
		return err
	}
	if err := fileio.WriteJSONAtomic(layout.Models(s.home), next); err != nil {
		return err
	}
	s.models = next
	s.revision++
	return nil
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
