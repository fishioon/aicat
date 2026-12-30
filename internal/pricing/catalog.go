package pricing

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
)

//go:embed prices.json.gz
var bundled []byte

var offline = sync.OnceValue(func() *Catalog {
	r, err := gzip.NewReader(bytes.NewReader(bundled))
	if err != nil {
		panic(err)
	}
	defer r.Close()
	c, err := decode(r)
	if err != nil {
		panic(err)
	}
	return c
})

type Catalog struct {
	providers map[string]map[string]*Price
	hosts     map[string]string
	makers    map[string]*Price
}

func decode(r io.Reader) (*Catalog, error) {
	var data map[string]struct {
		API    string
		Models map[string]struct {
			Cost      json.RawMessage
			Canonical string `json:"canonical_model_id"`
		}
	}
	dec := json.NewDecoder(r)
	if err := dec.Decode(&data); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("trailing catalog data")
	}
	c := &Catalog{providers: map[string]map[string]*Price{}, hosts: map[string]string{}, makers: map[string]*Price{}}
	for id, entry := range data {
		if u, err := url.Parse(entry.API); err == nil && u.Hostname() != "" {
			h := strings.ToLower(u.Hostname())
			if prev, exists := c.hosts[h]; exists && prev != id {
				c.hosts[h] = ""
			} else {
				c.hosts[h] = id
			}
		}
		models := map[string]*Price{}
		for name, m := range entry.Models {
			p := parsePrice(m.Cost)
			if p == nil {
				continue
			}
			models[strings.ToLower(name)] = p
		}
		if len(models) > 0 {
			c.providers[id] = models
		}
	}
	// Prefer a maker's own API over relays publishing the same model ID.
	// Stable order resolves regional editions consistently.
	for _, id := range slices.Sorted(maps.Keys(c.providers)) {
		models := c.providers[id]
		for _, name := range slices.Sorted(maps.Keys(data[id].Models)) {
			m := data[id].Models[name]
			maker, _, ok := strings.Cut(m.Canonical, "/")
			p := models[strings.ToLower(name)]
			if !ok || !ownAPI(id, maker) || p == nil || p.Same(Price{}) {
				continue
			}
			for _, key := range []string{bareID(name), bareID(m.Canonical)} {
				if c.makers[key] == nil {
					c.makers[key] = p
				}
				if c.makers[dashed(key)] == nil {
					c.makers[dashed(key)] = p
				}
			}
		}
	}
	if len(c.providers) == 0 {
		return nil, errors.New("empty price catalog")
	}
	return c, nil
}

func (c *Catalog) lookup(provider, host, base, model string) (Price, bool) {
	id := strings.ToLower(model)
	b := bareID(id)
	if plain, ok := unprofiled(b); ok {
		b = plain
	}
	simple, _ := unmarked(cutAt(cutAt(b, '('), ':'))
	names := []string{id, b, simple, dashed(simple)}
	if n := len(simple); n > 11 && simple[n-11] == '-' {
		if _, err := time.Parse("2006-01-02", simple[n-10:]); err == nil {
			names = append(names, simple[:n-11])
		}
	}
	if c != nil {
		if p, ok := c.find(provider, host, base, names); ok {
			return p, true
		}
	}
	return offline().find(provider, host, base, names)
}

func (catalog *Catalog) find(provider, host, base string, names []string) (Price, bool) {
	vendor := catalog.hosts[host]
	switch host {
	case "api.openai.com", "chatgpt.com", "chat.openai.com":
		vendor = "openai"
	case "api.anthropic.com":
		vendor = "anthropic"
	case "generativelanguage.googleapis.com":
		vendor = "google"
	case "api.x.ai":
		vendor = "xai"
	case "api.mistral.ai":
		vendor = "mistral"
	case "opencode.ai":
		vendor = "opencode"
		if strings.Contains(base, "/go/") {
			vendor = "opencode-go"
		}
	}
	if vendor == "" {
		vendor = provider
	}
	for _, name := range names {
		if p := catalog.providers[vendor][name]; p != nil {
			return *p, true
		}
	}
	for _, name := range names {
		if p := catalog.makers[name]; p != nil {
			return *p, true
		}
	}
	return Price{}, false
}

const maxCatalog = 32 << 20

func fetch(ctx context.Context, endpoint, path string) (*Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("price catalog: %s", res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxCatalog+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCatalog {
		return nil, errors.New("price catalog too large")
	}
	c, err := decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if len(c.providers["openai"]) == 0 || len(c.providers["anthropic"]) == 0 {
		return nil, errors.New("incomplete price catalog")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err == nil {
		err = fileio.ReplaceCache(path, raw)
	}
	return c, err
}

// Run publishes whole snapshots. A failed download never replaces a good file.
func Run(ctx context.Context, home string, publish func(*Catalog)) {
	path := layout.Prices(home)
	var delay time.Duration
	if f, err := os.Open(path); err == nil {
		if c, err := decode(io.LimitReader(f, maxCatalog)); err == nil {
			publish(c)
			if info, err := f.Stat(); err == nil {
				delay = min(24*time.Hour, time.Until(info.ModTime().Add(24*time.Hour)))
			}
		}
		f.Close()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c, err := fetch(ctx, "https://models.dev/api.json", path)
			if c != nil {
				publish(c)
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Warn("refresh model prices", "err", err)
				timer.Reset(time.Hour)
			} else {
				timer.Reset(24 * time.Hour)
			}
		}
	}
}
