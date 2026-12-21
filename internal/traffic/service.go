package traffic

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

type Service struct {
	mu        sync.RWMutex
	opts      Options
	next      ID
	nextBody  uint64
	records   map[ID]*Record
	order     []ID
	bodies    map[BodyID]*storedBody
	bodyBytes int64
	subs      map[*Subscription]struct{}
	closed    bool
	recorder  Recorder
}

func New(o Options) (*Service, error) {
	if o.MaxRecords == 0 {
		o.MaxRecords = 2000
	}
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = 256 << 10
	}
	if o.MaxTotalBodyBytes == 0 {
		o.MaxTotalBodyBytes = 64 << 20
	}
	if o.MaxRecords < 1 || o.MaxBodyBytes < 1 || o.MaxTotalBodyBytes < 1 {
		return nil, fmt.Errorf("traffic: all limits must be positive")
	}
	s := &Service{opts: o, records: map[ID]*Record{}, bodies: map[BodyID]*storedBody{}, subs: map[*Subscription]struct{}{}}
	s.recorder.s = s
	return s, nil
}

func (s *Service) Recorder() *Recorder { return &s.recorder }

func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Page{}, ErrClosed
	}
	return s.list(q), nil
}

func (s *Service) list(q Query) Page {
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	} else if limit > 2000 {
		limit = 2000
	}
	capacity := 0
	if q.Before == 0 && q.Host == "" && q.Method == "" && q.State == "" && q.Text == "" {
		capacity = min(limit, len(s.order))
	}
	p := Page{Items: make([]Summary, 0, capacity)}
	text := strings.ToLower(q.Text)
	host := strings.TrimSpace(q.Host)
	hostname := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
		hostname = host
	}
	for i := len(s.order) - 1; i >= 0; i-- {
		id := s.order[i]
		r := s.records[id]
		if (q.Before != 0 && id >= q.Before) || (q.Method != "" && !strings.EqualFold(q.Method, r.Method)) || (q.State != "" && q.State != r.State) {
			continue
		}
		if host != "" {
			if u, _ := url.Parse(r.URL); u == nil || (!strings.EqualFold(u.Hostname(), hostname) && !strings.EqualFold(u.Host, host)) {
				continue
			}
		}
		if text != "" && !strings.Contains(strings.ToLower(r.Method+" "+r.URL+" "+r.Error), text) {
			continue
		}
		if len(p.Items) == limit {
			p.NextPage = strconv.FormatUint(uint64(p.Items[len(p.Items)-1].ID), 10)
			break
		}
		p.Items = append(p.Items, r.Summary)
	}
	return p
}

func (s *Service) Get(ctx context.Context, id ID) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Record{}, ErrClosed
	}
	r, ok := s.records[id]
	if !ok {
		return Record{}, ErrNotFound
	}
	c := *r
	c.RequestReceived = cloneRequest(r.RequestReceived)
	if r.RequestSent != nil {
		v := cloneRequest(*r.RequestSent)
		c.RequestSent = &v
	}
	c.ResponseReceived, c.ResponseSent = cloneResponse(r.ResponseReceived), cloneResponse(r.ResponseSent)
	return c, nil
}

func (s *Service) OpenBody(ctx context.Context, id BodyID) (Body, error) {
	if err := ctx.Err(); err != nil {
		return Body{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Body{}, ErrClosed
	}
	b, ok := s.bodies[id]
	if !ok {
		return Body{}, ErrNotFound
	}
	return Body{Info: b.info, Reader: io.NopCloser(bytes.NewReader(bytes.Clone(b.data)))}, nil
}

func (s *Service) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	s.records, s.order, s.bodies, s.bodyBytes = map[ID]*Record{}, nil, map[BodyID]*storedBody{}, 0
	s.notify(0)
	return nil
}

func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	for sub := range s.subs {
		s.closeSub(sub)
	}
	s.records, s.order, s.bodies, s.bodyBytes = nil, nil, nil, 0
	return nil
}

func (s *Service) evict(id ID) {
	for _, key := range s.records[id].bodyIDs {
		s.bodyBytes -= int64(len(s.bodies[key].data))
		delete(s.bodies, key)
	}
	delete(s.records, id)
}
