package traffic

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// Subscription follows the latest limit records. Changes is a wake-up signal,
// not an event log. A blocked reader only retains IDs from its last window.
type Subscription struct {
	Changes <-chan struct{}
	signal  chan struct{}
	s       *Service
	limit   int
	ids     []ID
	updated map[ID]struct{}
	closed  bool
}

func (s *Service) Subscribe(limit int) (*Subscription, error) {
	if limit < 1 {
		return nil, fmt.Errorf("traffic: subscription limit must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	ch := make(chan struct{}, 1)
	sub := &Subscription{Changes: ch, signal: ch, s: s, limit: limit, updated: make(map[ID]struct{})}
	s.subs[sub] = struct{}{}
	return sub, nil
}

func (sub *Subscription) Close() error {
	sub.s.mu.Lock()
	defer sub.s.mu.Unlock()
	sub.s.closeSub(sub)
	return nil
}

func (s *Service) closeSub(sub *Subscription) {
	if sub.closed {
		return
	}
	sub.closed = true
	delete(s.subs, sub)
	close(sub.signal)
}

func (s *Service) notify(id ID) {
	for sub := range s.subs {
		if len(sub.ids) > 0 && id >= sub.ids[0] && id <= sub.ids[len(sub.ids)-1] {
			sub.updated[id] = struct{}{}
		}
		select {
		case sub.signal <- struct{}{}:
		default:
		}
	}
}

// Read returns the full window on first use and only changes thereafter.
// Begin appends increasing IDs. Eviction and Clear only remove a prefix.
func (sub *Subscription) Read(ctx context.Context) (items []Summary, removed []ID, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s := sub.s
	s.mu.Lock()
	if sub.closed {
		s.mu.Unlock()
		return nil, nil, ErrClosed
	}
	select {
	case <-sub.signal:
	default:
	}
	order := s.order[max(0, len(s.order)-sub.limit):]
	cut := 0
	for cut < len(sub.ids) && (len(order) == 0 || sub.ids[cut] < order[0]) {
		cut++
	}
	removed = append([]ID{}, sub.ids[:cut]...)
	kept := sub.ids[cut:]
	added := order[len(kept):]
	items = make([]Summary, 0, len(added)+len(sub.updated))
	for id := range sub.updated {
		if len(kept) > 0 && id >= kept[0] {
			items = append(items, s.records[id].Summary)
		}
	}
	clear(sub.updated)
	n := len(items)
	for _, id := range added {
		items = append(items, s.records[id].Summary)
	}
	sub.ids = append(kept, added...)
	s.mu.Unlock()
	slices.SortFunc(items[:n], func(a, b Summary) int { return cmp.Compare(a.ID, b.ID) })
	return items, removed, nil
}
