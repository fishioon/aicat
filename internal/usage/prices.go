package usage

import (
	"context"

	"github.com/fishioon/aicat/internal/pricing"
)

type priceKey struct{ provider, model string }
type charge struct {
	usd             float64
	priced, unknown bool
}

// Both the incremental totals and the cached lookups belong to one price list.
func (s *Store) SetSources(policies map[string]pricing.Policy, sources map[string]pricing.Source, revision uint64) {
	s.summaryMu.Lock()
	defer s.summaryMu.Unlock()
	if revision < s.revision {
		return
	}
	s.revision = revision
	s.prices.Sources, s.prices.Policies = sources, policies
	s.windows, s.tariffs = nil, nil
}

func (s *Store) RefreshPrices(ctx context.Context, home string) {
	// A proxy with no model usage has no reason to contact models.dev.
	select {
	case <-ctx.Done():
		return
	case <-s.priceDemand:
	}
	pricing.Run(ctx, home, func(c *pricing.Catalog) {
		s.summaryMu.Lock()
		defer s.summaryMu.Unlock()
		s.prices.Catalog = c
		s.windows, s.tariffs = nil, nil
	})
}

func (s *Store) charge(r Record, model string) charge {
	if r.Input+r.Output+r.CacheRead+r.CacheWrite == 0 {
		return charge{}
	}
	k := priceKey{r.Provider, model}
	p, found := s.tariffs[k]
	if !found {
		if s.tariffs == nil {
			s.tariffs = map[priceKey]*pricing.Price{}
		}
		if price, ok := s.prices.Lookup(k.provider, k.model); ok {
			p = &price
		}
		s.tariffs[k] = p
	}
	if p == nil {
		return charge{unknown: true}
	}
	return charge{priced: true, usd: p.In(r.At).CostSplit(int(r.Input), int(r.Output), int(r.CacheRead), int(r.CacheWrite), int(r.CacheWrite1h))}
}
