package messages

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/fileio"
)

const PresentationUpdated = "org.aicat.room.presentation.updated.v1"
const presentationsUpdated = "org.aicat.room.presentations.updated.v1"

type PersonPresentation struct {
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Avatar   string `json:"avatar"`
}

type RoomPresentation struct {
	RoomID  string                        `json:"roomid"`
	Name    string                        `json:"name"`
	Avatar  string                        `json:"avatar"`
	Kind    string                        `json:"kind"`
	Members map[string]PersonPresentation `json:"members"`
}

func validDisplayText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n")
}

func validAvatar(value string) bool {
	if value == "" {
		return true
	}
	parsed, err := url.Parse(value)
	return err == nil && len(value) <= 4096 && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func (value RoomPresentation) validate() error {
	if value.RoomID == "" || !validDisplayText(value.RoomID, 256) || !validDisplayText(value.Name, 1024) || !validAvatar(value.Avatar) || (value.Kind != "" && value.Kind != "direct" && value.Kind != "group" && value.Kind != "system") {
		return errors.New("无效会话展示信息")
	}
	for id, person := range value.Members {
		if id == "" || !validDisplayText(id, 256) || !validDisplayText(person.Name, 1024) || !validDisplayText(person.Username, 256) || !validAvatar(person.Avatar) {
			return errors.New("无效会话成员信息")
		}
	}
	return nil
}

func (s *Inbox) updatePresentations(source string, raw json.RawMessage) error {
	var event struct {
		Event
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &event) != nil || event.SpecVersion != "1.0" || event.Source != source || event.ContentType != "application/json" || event.ID == "" {
		return errors.New("无效会话展示信息")
	}
	var rooms []RoomPresentation
	switch event.Type {
	case PresentationUpdated:
		rooms = make([]RoomPresentation, 1)
		if json.Unmarshal(event.Data, &rooms[0]) != nil {
			return errors.New("无效会话展示信息")
		}
	case presentationsUpdated:
		var batch struct {
			Rooms []RoomPresentation `json:"rooms"`
		}
		if json.Unmarshal(event.Data, &batch) != nil || len(batch.Rooms) == 0 || len(batch.Rooms) > 64 {
			return errors.New("无效会话资料批次")
		}
		rooms = batch.Rooms
	default:
		return errors.New("无效会话展示信息")
	}
	seen := make(map[string]bool, len(rooms))
	for _, room := range rooms {
		if err := room.validate(); err != nil {
			return err
		}
		if seen[room.RoomID] {
			return errors.New("批次中会话资料重复")
		}
		seen[room.RoomID] = true
	}

	s.rooms.logMu.Lock()
	defer s.rooms.logMu.Unlock()
	write := func(room RoomPresentation) error {
		return writeJSON(filepath.Join(s.rooms.directory(source, room.RoomID), "presentation.json"), room)
	}
	if len(rooms) == 1 {
		return write(rooms[0])
	}
	parent := filepath.Join(s.rooms.home, "rooms")
	if err := prepareDir(parent); err != nil {
		return err
	}
	var mkdirErr error
	for _, room := range rooms {
		dir := s.rooms.directory(source, room.RoomID)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			mkdirErr = err
			break
		}
	}
	if err := errors.Join(mkdirErr, fileio.SyncDir(parent)); err != nil {
		return err
	}
	for chunk := range slices.Chunk(rooms, 8) {
		var group sync.WaitGroup
		errs := make([]error, len(chunk))
		for i, room := range chunk {
			group.Go(func() { errs[i] = write(room) })
		}
		group.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
	return nil
}

func readPresentation(home, id string) (RoomPresentation, error) {
	var value RoomPresentation
	file := filepath.Join(home, "rooms", id, "presentation.json")
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return value, errors.New("会话展示信息无效")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return value, err
	}
	err = json.Unmarshal(raw, &value)
	return value, err
}
