package messages

import (
	"os"
	"path/filepath"
	"sync"
)

type Inbox struct {
	rooms     *roomStore
	ingressMu sync.Mutex
}

const MaxEventBytes = 256 << 10

func NewInbox(home, channel string) *Inbox {
	return &Inbox{rooms: newRoomStore(home, channel)}
}

func (s *Inbox) KnownRoom(source, room string) bool {
	info, err := os.Stat(filepath.Join(s.rooms.directory(source, room), "context", "messages.log"))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}
