package codex

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
)

const (
	modelsDevDefaultURL = "https://models.dev/api.json"
	staleAfter          = 24 * time.Hour
	tagMark             = "+aicat-"
)

type CatalogInfo struct {
	Name    string
	Context int
	Efforts []string
	Images  bool
}

type Catalog struct {
	path, url string
	client    *http.Client
	syncMu    sync.Mutex
	mu        sync.RWMutex
	loaded    bool
	byID      map[string]CatalogInfo
}

func OpenCatalog(path, url string) *Catalog {
	return &Catalog{path: path, url: url, client: kit.DirectClient(time.Minute)}
}

func (c *Catalog) Lookup(id string) (CatalogInfo, bool) {
	byID := c.load()
	b := bareID(id)
	for _, want := range []string{b, cutAt(b, '('), cutAt(b, ':')} {
		if info, ok := byID[want]; ok {
			info.Efforts = slices.Clone(info.Efforts)
			return info, true
		}
	}
	return CatalogInfo{}, false
}

func (c *Catalog) KeepFresh(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if st, err := os.Stat(c.path); err != nil || time.Since(st.ModTime()) > staleAfter {
			if err := c.Sync(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("sync models.dev failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *Catalog) Sync(ctx context.Context) error {
	if !c.syncMu.TryLock() {
		return nil
	}
	defer c.syncMu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "aicat")
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	byID, err := parseCatalog(b)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	if err = fileio.ReplaceCache(c.path, b); err != nil {
		return err
	}
	c.mu.Lock()
	c.byID, c.loaded = byID, true
	c.mu.Unlock()
	return nil
}

func (c *Catalog) load() map[string]CatalogInfo {
	c.mu.RLock()
	if c.loaded {
		defer c.mu.RUnlock()
		return c.byID
	}
	c.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		c.loaded = true
		if b, err := os.ReadFile(c.path); err == nil {
			if byID, err := parseCatalog(b); err == nil {
				c.byID = byID
			} else {
				slog.Warn("read models.dev cache failed", "path", c.path, "err", err)
			}
		}
	}
	return c.byID
}

func addVote[T comparable](m map[string]map[T]int, id string, v T) {
	if m[id] == nil {
		m[id] = map[T]int{}
	}
	m[id][v]++
}

func bestVote[T comparable](by map[T]int, less func(a, b T) bool) T {
	var best T
	n := 0
	for v, c := range by {
		if c > n || c == n && less(v, best) {
			best, n = v, c
		}
	}
	return best
}

func parseCatalog(b []byte) (map[string]CatalogInfo, error) {
	var all map[string]struct {
		Models map[string]struct {
			Name      string `json:"name"`
			Reasoning []struct {
				Type   string   `json:"type"`
				Values []string `json:"values"`
			} `json:"reasoning_options"`
			Modalities struct {
				Input []string `json:"input"`
			} `json:"modalities"`
			Limit struct {
				Context int `json:"context"`
				Input   int `json:"input"`
			} `json:"limit"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &all); err != nil || len(all) == 0 {
		return nil, errors.New("返回的不是 models.dev 目录")
	}
	names, levels := map[string]map[string]int{}, map[string]map[string]int{}
	windows, images := map[string]map[int]int{}, map[string]int{}
	seen, once := map[string]bool{}, map[string]bool{}
	for pid, p := range all {
		for _, key := range slices.Sorted(maps.Keys(p.Models)) {
			m, id := p.Models[key], bareID(key)
			if once[pid+"\x00"+id] {
				continue
			}
			once[pid+"\x00"+id], seen[id] = true, true
			if m.Name != "" {
				addVote(names, id, m.Name)
			}
			for _, r := range m.Reasoning {
				if r.Type == "effort" && len(r.Values) > 0 {
					addVote(levels, id, strings.Join(r.Values, ","))
				}
			}
			if w := cmp.Or(m.Limit.Input, m.Limit.Context); w > 0 {
				addVote(windows, id, w)
			}
			if slices.Contains(m.Modalities.Input, "image") {
				images[id]++
			} else {
				images[id]--
			}
		}
	}
	lessStr := func(a, b string) bool {
		ca, cb := strings.Count(a, ","), strings.Count(b, ",")
		return ca < cb || ca == cb && a < b
	}
	byID := make(map[string]CatalogInfo, len(seen))
	for id := range seen {
		info := CatalogInfo{
			Name:    bestVote(names[id], lessStr),
			Context: bestVote(windows[id], func(a, b int) bool { return a < b }),
			Images:  images[id] > 0,
		}
		if l := bestVote(levels[id], lessStr); l != "" {
			info.Efforts = strings.Split(l, ",")
		}
		byID[id] = info
	}
	return byID, nil
}

func bareID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		return id[i+1:]
	}
	return id
}

func cutAt(s string, sep byte) string {
	if i := strings.IndexByte(s, sep); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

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

func (h *Handler) entries(after int, forRoom bool) []entry {
	models := h.providers.ResponsesModels()
	details := make([]CatalogInfo, len(models))
	names, supplemented := make([]string, len(models)), make([]bool, len(models))
	owners, collisions := map[string]string{}, map[string]bool{}
	claim := func(name, id string) {
		if name == "" {
			return
		}
		if owner, ok := owners[name]; ok && owner != id {
			collisions[name] = true
		}
		owners[name] = id
	}
	for i, m := range models {
		var known bool
		if h.catalog != nil {
			details[i], known = h.catalog.Lookup(m.ID)
		}
		if !known && forRoom {
			// Keep Codex's view_image fallback when the provider omits modalities.
			details[i].Images = true
		}
		names[i] = m.Name
		if names[i] == "" || names[i] == m.ID {
			names[i], supplemented[i] = cmp.Or(details[i].Name, m.ID), true
		}
		id := m.Provider + "/" + m.ID
		claim(id, id)
		claim(names[i], id)
	}
	out, counts := make([]entry, len(models)), make(map[string]int, len(models))
	for i, m := range models {
		info, name := details[i], names[i]
		if supplemented[i] && collisions[name] {
			name = m.ID
		}
		e := entry{
			Slug: m.Provider + "/" + m.ID, DisplayName: name + " · " + m.ProviderName, Description: name + " (" + m.ProviderName + ") via aicat",
			Efforts: []level{}, Shell: "unified_exec", Visibility: "list", InAPI: true,
			Priority: after + i + 1, ApplyPatch: "freeform", Tools: []string{}, Modalities: []string{"text"},
		}
		e.Messages.Instructions = "You are Codex, a coding agent."
		if forRoom {
			// Room follow-ups use non-interrupting messages to running subagents.
			e.MultiAgentVersion = "v2"
		}
		e.Truncation.Mode, e.Truncation.Limit = "tokens", 10000
		if m.Images != nil && *m.Images || m.Images == nil && info.Images {
			e.Modalities = append(e.Modalities, "image")
		}
		if c := cmp.Or(m.Context, info.Context); c > 0 {
			e.Context = &c
		}
		levels := m.Efforts
		if len(levels) == 0 {
			levels = info.Efforts
		}
		for _, effort := range levels {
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
		counts[e.DisplayName]++
		out[i] = e
	}
	for i, e := range out {
		if counts[e.DisplayName] >= 2 {
			m := models[i]
			name := strings.TrimSuffix(e.DisplayName, " · "+m.ProviderName)
			out[i].DisplayName = name + " (" + m.Provider + "/" + m.ID + ") · " + m.ProviderName
		}
	}
	return out
}

// Room app-servers read this catalog directly, even when the Codex proxy extension is off.
func (g *Gateway) CacheRoomModels(path, role string) {
	var mu sync.Mutex
	refresh := func() {
		// Take the snapshot inside the lock so concurrent saves cannot publish an older list last.
		mu.Lock()
		defer mu.Unlock()
		if err := g.h.writeRoomModels(path, role); err != nil {
			slog.Warn("write Room Codex model catalog failed", "path", path, "err", err)
		}
	}
	g.h.providers.OnChange(refresh)
	refresh()
}

func (h *Handler) writeRoomModels(path, role string) error {
	models := h.entries(0, true)
	for i := range models {
		models[i].Messages.Instructions = role
	}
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

func (h *Handler) tag() string {
	b, _ := json.Marshal(h.entries(0, false))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func withTag(etag, tag string) string {
	if strings.HasSuffix(etag, `"`) && len(etag) > 1 {
		return strings.TrimSuffix(etag, `"`) + tagMark + tag + `"`
	}
	return etag + tagMark + tag
}
