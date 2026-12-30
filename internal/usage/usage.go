package usage

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/pricing"
)

const (
	AgentHeader = "X-Aicat-Agent"
	Path        = "/api/usage"
	keep        = 31 * 24 * time.Hour
	minDecodeMs = 100
)

var (
	Periods = []string{"today", "7d", "30d"}
	known   = map[string]string{
		"claude": "Claude Code", "claude-cli": "Claude Code", "claude-code": "Claude Code", "claude-desktop": "Claude Desktop",
		"opencode": "OpenCode", "cursor": "Cursor", "cline": "Cline",
		"roo-code": "Roo Code", "kilo-code": "Kilo Code", "zed": "Zed",
		"goose": "Goose", "aider": "Aider", "crush": "Crush",
		"gemini-cli": "Gemini CLI", "qwen-code": "Qwen Code",
	}
)

func init() {
	for _, p := range agentcatalog.Packages() {
		for _, ua := range p.UserAgents {
			known[ua] = p.Name
		}
	}
}

func AgentOf(h http.Header) string {
	if name := strings.TrimSpace(h.Get(AgentHeader)); name != "" {
		return name
	}
	ua := strings.TrimSpace(h.Get("User-Agent"))
	if i := strings.IndexAny(ua, "/ ("); i >= 0 {
		ua = ua[:i]
	}
	if name, ok := known[strings.ToLower(ua)]; ok {
		return name
	}
	return ua
}

type Record struct {
	At           time.Time `json:"t"`
	Agent        string    `json:"agent,omitempty"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	Served       string    `json:"served,omitempty"`
	API          string    `json:"api"`
	Status       int       `json:"status,omitempty"`
	Error        string    `json:"err,omitempty"`
	Input        int64     `json:"in,omitempty"`
	Output       int64     `json:"out,omitempty"`
	CacheRead    int64     `json:"cache_read,omitempty"`
	CacheWrite   int64     `json:"cache_write,omitempty"`
	CacheWrite1h int64     `json:"cache_write_1h,omitempty"`
	Ms           int64     `json:"ms"`
	TTFTMs       int64     `json:"ttft_ms,omitempty"`
}

func (r Record) Failed() bool { return r.Error != "" || r.Status >= 400 || r.Status == 0 }

type Store struct {
	mu           sync.Mutex
	path         string
	file         *os.File
	records      []Record
	pruned       int64
	prunedBefore time.Time

	// Keep aggregation outside the lock used for appending records.
	summaryMu   sync.Mutex
	windows     map[string]*summaryWindow
	prices      pricing.Table
	revision    uint64
	tariffs     map[priceKey]*pricing.Price
	priceDemand chan struct{}
}

func Open(home string) (*Store, error) {
	if err := os.MkdirAll(layout.State(home), 0700); err != nil {
		return nil, err
	}
	path := layout.Usage(home)
	s := &Store{path: path, priceDemand: make(chan struct{}, 1)}
	if f, err := os.Open(path); err == nil {
		since := time.Now().Add(-keep)
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 64<<10), 1<<20)
		for scan.Scan() {
			var r Record
			if json.Unmarshal(scan.Bytes(), &r) == nil && r.At.After(since) {
				s.records = append(s.records, r)
			}
		}
		f.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	s.file = f
	return s, nil
}

func (s *Store) Append(r Record) {
	if s == nil {
		return
	}
	line, err := json.Marshal(r)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	if cut := time.Now().Add(-keep); len(s.records) > 0 && s.records[0].At.Before(cut) {
		i := 0
		for i < len(s.records) && s.records[i].At.Before(cut) {
			i++
		}
		s.records = s.records[i:]
		s.pruned += int64(i)
		if cut.After(s.prunedBefore) {
			s.prunedBefore = cut
		}
	}
	if s.file != nil {
		if _, err := s.file.Write(append(line, '\n')); err != nil {
			slog.Error("append usage failed", "err", err)
		}
	}
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

type Group struct {
	Cost       float64 `json:"cost"`
	Priced     int     `json:"priced"`
	Unpriced   int     `json:"unpriced"`
	Key        string  `json:"key"`
	Name       string  `json:"name"`
	Requests   int     `json:"requests"`
	Failures   int     `json:"failures"`
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	AvgMs      float64 `json:"avgMs"`
	TTFTMs     float64 `json:"ttftMs"`
	Speed      float64 `json:"speed"`

	ms, ttft, ttftN, decodeOut, decodeMs int64
}

type Bucket struct {
	Start    time.Time        `json:"start"`
	Requests int              `json:"requests"`
	Tokens   map[string]int64 `json:"tokens"`
}

type Report struct {
	HasHistory bool     `json:"hasHistory"`
	Period     string   `json:"period"`
	Total      Group    `json:"total"`
	Buckets    []Bucket `json:"buckets"`
	Models     []Group  `json:"models"`
	Providers  []Group  `json:"providers"`
	Agents     []Group  `json:"agents"`
}

func (s *Report) Name(name func(id string) string) {
	for i := range s.Providers {
		if n := name(s.Providers[i].Key); n != "" {
			s.Providers[i].Name = n
		}
	}
}

func (g *Group) add(r Record, fee charge) {
	g.Cost += fee.usd
	if fee.priced {
		g.Priced++
	} else if fee.unknown {
		g.Unpriced++
	}
	g.Requests++
	g.Input += r.Input
	g.Output += r.Output
	g.CacheRead += r.CacheRead
	g.CacheWrite += r.CacheWrite
	if r.Failed() {
		g.Failures++
		return
	}
	g.ms += r.Ms
	if r.TTFTMs > 0 {
		g.ttft += r.TTFTMs
		g.ttftN++
		if d := r.Ms - r.TTFTMs; d >= minDecodeMs && r.Output > 0 {
			g.decodeOut += r.Output
			g.decodeMs += d
		}
	}
}

func (g *Group) finish() {
	if n := g.Requests - g.Failures; n > 0 {
		g.AvgMs = float64(g.ms) / float64(n)
	}
	if g.ttftN > 0 {
		g.TTFTMs = float64(g.ttft) / float64(g.ttftN)
	}
	if g.decodeMs > 0 {
		g.Speed = float64(g.decodeOut) / (float64(g.decodeMs) / 1000)
	}
}

func (g Group) tokens() int64 { return g.Input + g.Output + g.CacheRead + g.CacheWrite }

type groupMap map[string]*Group

func (m groupMap) add(key string, r Record, fee charge) {
	g := m[key]
	if g == nil {
		g = &Group{Key: key, Name: key}
		m[key] = g
	}
	g.add(r, fee)
}

func (m groupMap) list() []Group {
	res := make([]Group, 0, len(m))
	for _, g := range m {
		g.finish()
		res = append(res, *g)
	}
	slices.SortFunc(res, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.tokens(), a.tokens()), cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Key, b.Key))
	})
	return res
}

type summaryWindow struct {
	from                      time.Time
	next                      int64
	total                     Group
	buckets                   []Bucket
	models, providers, agents groupMap
}

func newSummaryWindow(from time.Time, days int) *summaryWindow {
	n := days
	if days == 1 {
		n = 24
	}
	w := &summaryWindow{
		from: from, buckets: make([]Bucket, n),
		models: groupMap{}, providers: groupMap{}, agents: groupMap{},
	}
	y, m, d := from.Date()
	for i := range n {
		start := from.AddDate(0, 0, i)
		if days == 1 {
			start = time.Date(y, m, d, i, 0, 0, 0, from.Location())
		}
		w.buckets[i] = Bucket{Start: start, Tokens: map[string]int64{}}
	}
	return w
}

func (s *Store) Summary(period string, now time.Time) (Report, error) {
	days := map[string]int{"today": 1, "7d": 7, "30d": 30}[period]
	if days == 0 {
		return Report{}, errors.New("period 只能是 today、7d 或 30d")
	}
	y, m, d := now.Date()
	from := time.Date(y, m, d-days+1, 0, 0, 0, 0, now.Location())
	s.summaryMu.Lock()
	defer s.summaryMu.Unlock()
	// Append never modifies existing records, even when pruning the prefix.
	s.mu.Lock()
	records, pruned, prunedBefore := s.records, s.pruned, s.prunedBefore
	s.mu.Unlock()

	if len(records) > 0 {
		select {
		case s.priceDemand <- struct{}{}:
		default:
		}
	}
	hourly := period == "today"
	w := s.windows[period]
	if w != nil && w.from != from {
		s.tariffs = nil
	}
	if w == nil || w.from != from || from.Before(prunedBefore) {
		w = newSummaryWindow(from, days)
		if s.windows == nil {
			s.windows = make(map[string]*summaryWindow)
		}
		s.windows[period] = w
	}
	// An absolute cursor survives pruning records before this period.
	start := max(0, w.next-pruned)
	fromMid := time.Date(from.Year(), from.Month(), from.Day(), 12, 0, 0, 0, time.UTC)
	for _, r := range records[start:] {
		if r.At.Before(from) {
			continue
		}
		at := r.At.In(now.Location())
		ry, rm, rd := at.Date()
		var i int
		if hourly {
			if ry != y || rm != m || rd != d {
				continue
			}
			i = at.Hour()
		} else {
			i = int(time.Date(ry, rm, rd, 12, 0, 0, 0, time.UTC).Sub(fromMid) / (24 * time.Hour))
		}
		if i < 0 || i >= len(w.buckets) {
			continue
		}
		model := cmp.Or(r.Model, r.Served)
		fee := s.charge(r, model)
		w.total.add(r, fee)
		w.buckets[i].Requests++
		w.buckets[i].Tokens[model] += r.Input + r.Output + r.CacheRead + r.CacheWrite
		w.models.add(model, r, fee)
		w.providers.add(r.Provider, r, fee)
		w.agents.add(cmp.Or(r.Agent, "other"), r, fee)
	}
	w.next = pruned + int64(len(records))
	// Reports are owned by callers. In particular, Name rewrites provider labels.
	out := Report{
		HasHistory: len(records) > 0,
		Period:     period, Total: w.total, Buckets: slices.Clone(w.buckets),
		Models: w.models.list(), Providers: w.providers.list(), Agents: w.agents.list(),
	}
	for i := range out.Buckets {
		out.Buckets[i].Tokens = maps.Clone(w.buckets[i].Tokens)
	}
	out.Total.finish()
	return out, nil
}

func Handler(s *Store, name func(id string) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		sum, err := s.Summary(cmp.Or(r.URL.Query().Get("period"), "today"), time.Now())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if name != nil {
			sum.Name(name)
		}
		kit.WriteJSON(w, http.StatusOK, sum)
	})
}
