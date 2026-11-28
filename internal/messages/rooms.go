package messages

import (
	"path/filepath"
	"sync"
)

type roomStore struct {
	home, channel string
	logMu         *sync.Mutex
	tasks         *taskStore
}

var roomLogLocks sync.Map

func newRoomStore(home, channel string) *roomStore {
	lock, _ := roomLogLocks.LoadOrStore(filepath.Clean(home), &sync.Mutex{})
	return &roomStore{home: home, channel: channel, logMu: lock.(*sync.Mutex), tasks: newTaskStore()}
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
