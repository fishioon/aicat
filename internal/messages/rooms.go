package messages

import (
	"path/filepath"
	"sync"
)

const recentIDLimit = 256

type recentIDs struct {
	order []string
	set   map[string]struct{}
}

func newRecentIDs() *recentIDs {
	return &recentIDs{set: map[string]struct{}{}}
}

func (r *recentIDs) has(id string) bool {
	_, ok := r.set[id]
	return ok
}

func (r *recentIDs) add(id string) {
	if id == "" {
		return
	}
	if _, ok := r.set[id]; ok {
		return
	}
	r.set[id] = struct{}{}
	r.order = append(r.order, id)
	if len(r.order) > recentIDLimit {
		evicted := r.order[0]
		r.order = r.order[1:]
		delete(r.set, evicted)
	}
}

type roomStore struct {
	home, channel string
	logMu         *sync.Mutex
	tasks         *taskStore
	seenMu        sync.Mutex
	seen          map[string]*recentIDs
}

var roomLogLocks sync.Map

func newRoomStore(home, channel string) *roomStore {
	lock, _ := roomLogLocks.LoadOrStore(filepath.Clean(home), &sync.Mutex{})
	return &roomStore{home: home, channel: channel, logMu: lock.(*sync.Mutex), tasks: newTaskStore(), seen: map[string]*recentIDs{}}
}

func (s *roomStore) recent(source, room string) (*recentIDs, error) {
	key := roomID(s.channel, source, room)
	s.seenMu.Lock()
	cache := s.seen[key]
	s.seenMu.Unlock()
	if cache != nil {
		return cache, nil
	}
	rows, err := (&Inbox{rooms: s}).Read(source, room, 200)
	if err != nil {
		return nil, err
	}
	cache = newRecentIDs()
	for _, row := range rows {
		cache.add(row.ID)
	}
	s.seenMu.Lock()
	if existing := s.seen[key]; existing != nil {
		cache = existing
	} else {
		s.seen[key] = cache
	}
	s.seenMu.Unlock()
	return cache, nil
}

func (s *roomStore) remember(source, room string, records []*Record) {
	key := roomID(s.channel, source, room)
	s.seenMu.Lock()
	cache := s.seen[key]
	if cache != nil {
		for _, r := range records {
			cache.add(r.Event.Data.ID)
		}
	}
	s.seenMu.Unlock()
}

func (s *roomStore) directory(source, room string) string {
	return filepath.Join(s.home, "rooms", roomID(s.channel, source, room))
}

func (s *roomStore) appendRoom(source, room string, records []*Record) error {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if err := s.register(source, room, records[0].RecordedAt); err != nil {
		return err
	}
	return appendJSONL(filepath.Join(s.directory(source, room), "context", "messages.log"), records)
}
