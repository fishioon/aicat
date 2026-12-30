// Package pricing resolves USD token tariffs. Refresh the vendored subset with
// python3 internal/pricing/sync.py /path/to/magpie (no checkout change needed).
package pricing

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

type Policy struct {
	Rate   float64             `yaml:"rate"`
	Models map[string]Override `yaml:"models"`
}

type Override Price

func (p *Override) UnmarshalYAML(n *yaml.Node) error {
	var data map[string]any
	if err := n.Decode(&data); err != nil {
		return err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	price := parsePrice(b)
	if price == nil {
		return fmt.Errorf("invalid price, expected input and output in USD per million tokens")
	}
	*p = Override(*price)
	return nil
}

func parsePrice(b []byte) *Price {
	var required struct{ Input, Output *float64 }
	var p Price
	if len(b) == 0 || json.Unmarshal(b, &required) != nil || required.Input == nil || required.Output == nil ||
		json.Unmarshal(b, &p) != nil || !p.Within(PriceMost) ||
		(p.Peak != "" && !slices.Contains(Peaks, p.Peak)) {
		return nil
	}
	return &p
}

// OpenRouter lists USD per token. A malformed optional price must not break
// model discovery, and a missing price must not silently turn into a zero.
func Listed(magpie, standard json.RawMessage) *Price {
	if p := parsePrice(magpie); p != nil {
		return p
	}
	if len(standard) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(standard, &fields) != nil {
		return nil
	}
	var p Price
	for key, dst := range map[string]*float64{"prompt": &p.Input, "completion": &p.Output, "input_cache_read": &p.CacheRead, "input_cache_write": &p.CacheWrite} {
		raw, ok := fields[key]
		if !ok && strings.HasPrefix(key, "input_cache_") {
			continue
		}
		v, err := strconv.ParseFloat(strings.Trim(string(raw), `"`), 64)
		if err != nil {
			return nil
		}
		*dst = v * 1e6
	}
	if !p.Within(PriceMost) {
		return nil
	}
	return &p
}

type Source struct {
	BaseURL string
	Listed  map[string]Price
}

type Table struct {
	Catalog  *Catalog
	Sources  map[string]Source
	Policies map[string]Policy
}

func (t Table) Lookup(provider, model string) (Price, bool) {
	policy, src := t.Policies[provider], t.Sources[provider]
	host := provider
	if u, err := url.Parse(src.BaseURL); err == nil && u.Hostname() != "" {
		host = strings.ToLower(u.Hostname())
	}
	custom, manual := policy.Models[model]
	p, ok := Price(custom), manual
	if !ok {
		p, ok = src.Listed[model]
	}
	if !ok {
		p, ok = t.Catalog.lookup(provider, host, src.BaseURL, model)
	}
	if !ok {
		return Price{}, false
	}
	// OneHourFor fills missing tier fields. Keep shared catalog entries immutable.
	p.Tiers = slices.Clone(p.Tiers)
	OneHourFor(model, &p)
	if !manual && policy.Rate > 0 && policy.Rate != 1 {
		p = p.Times(policy.Rate)
	}
	if p.Peak == "" {
		p.Peak = peakFor(host, src.BaseURL, bareID(model))
	}
	return p, p.Within(1e18)
}

func peakFor(host, base, model string) Peak {
	switch host {
	case "api.deepseek.com", "deepseek":
		return PeakDeepSeek
	case "api.commandcode.ai", "commandcode":
		switch model {
		case "deepseek-v4.1-flash", "deepseek-v4.1-flash-fast", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp", "deepseek-v4-pro":
			return PeakWeekdays
		}
	case "opencode.ai", "opencode-go":
		if (host == "opencode-go" || strings.Contains(base, "/go/")) && (model == "deepseek-v4.1-flash" || model == "deepseek-v4-pro") {
			return PeakWeekdays
		}
	case "ollama.com", "ollama-cloud":
		if m := cutAt(model, ':'); m == "deepseek-v4.1-flash" || m == "deepseek-v4-pro" {
			return PeakOllama
		}
	}
	return ""
}
