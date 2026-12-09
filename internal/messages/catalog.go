package messages

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type RoomIdentity struct {
	ID           string `json:"id"`
	Channel      string `json:"channel"`
	Source       string `json:"source"`
	Conversation string `json:"conversation"`
	CreatedAt    string `json:"createdAt"`
}

const roomRecordVersion = 2

type RoomRecord struct {
	Version      int               `json:"version"`
	ID           string            `json:"id"`
	Channel      string            `json:"channel"`
	Source       string            `json:"source"`
	Conversation string            `json:"conversation"`
	CreatedAt    string            `json:"createdAt"`
	Settings     *roomOverrides    `json:"settings,omitempty"`
	Runtime      *roomRuntimeState `json:"runtime,omitempty"`
}

type roomRuntimeState struct {
	HeadersHash      string `json:"headersHash,omitempty"`
	ThreadID         string `json:"threadId,omitempty"`
	InstructionsHash string `json:"instructionsHash,omitempty"`
	ContextHash      string `json:"contextHash,omitempty"`
	Model            string `json:"model,omitempty"`
}

type RoomSummary struct {
	RoomIdentity
	DisplayName  string              `json:"displayName"`
	Presentation RoomPresentation    `json:"presentation"`
	LastMessage  string              `json:"lastMessage"`
	UpdatedAt    time.Time           `json:"updatedAt"`
	Settings     config.RoomSettings `json:"settings"`
}

var roomCatalogMu sync.Mutex

func roomID(channel, source, conversation string) string {
	return digest([]byte(channel + "\x00" + source + "\x00" + conversation))
}

func readRoomIdentity(home, id string) (RoomIdentity, error) {
	record, err := readRoomRecord(home, id)
	if err != nil {
		return RoomIdentity{}, err
	}
	return record.identity(), nil
}

func (record RoomRecord) identity() RoomIdentity {
	return RoomIdentity{ID: record.ID, Channel: record.Channel, Source: record.Source, Conversation: record.Conversation, CreatedAt: record.CreatedAt}
}

func readRoomRecord(home, id string) (RoomRecord, error) {
	if !config.ValidRoomID(id) {
		return RoomRecord{}, errors.New("无效 Room ID")
	}
	file := filepath.Join(home, "rooms", id, "room.json")
	info, err := os.Lstat(file)
	if err != nil {
		return RoomRecord{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return RoomRecord{}, errors.New("Room 记录无效")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return RoomRecord{}, err
	}
	var record RoomRecord
	if json.Unmarshal(raw, &record) != nil || record.Version != roomRecordVersion || record.ID != id || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != id {
		return RoomRecord{}, errors.New("Room 记录无效")
	}
	return record, nil
}

func (s *roomStore) register(source, conversation, timestamp string) error {
	roomCatalogMu.Lock()
	defer roomCatalogMu.Unlock()
	id := roomID(s.channel, source, conversation)
	_, err := readRoomIdentity(s.home, id)
	if err == nil {
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Join(s.home, "rooms", id)
	if err := prepareDir(dir); err != nil {
		return err
	}
	contextDir := filepath.Join(dir, "context")
	mkdirErr := os.Mkdir(contextDir, 0700)
	if mkdirErr != nil && !os.IsExist(mkdirErr) {
		return mkdirErr
	}
	err = s.writeRecord(RoomRecord{Version: roomRecordVersion, ID: id, Channel: s.channel, Source: source, Conversation: conversation, CreatedAt: timestamp})
	if err != nil && mkdirErr == nil {
		return errors.Join(err, os.Remove(contextDir))
	}
	return err
}

func ListRooms(ctx context.Context, home string) ([]RoomSummary, error) {
	entries, err := os.ReadDir(filepath.Join(home, "rooms"))
	if os.IsNotExist(err) {
		return []RoomSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []RoomSummary{}
	stores := map[string]*roomStore{}
	defaults := map[[2]string]config.RoomSettings{}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !config.ValidRoomID(entry.Name()) {
			continue
		}
		record, err := readRoomRecord(home, entry.Name())
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", entry.Name(), err)
		}
		identity := record.identity()
		info, err := os.Stat(filepath.Join(home, "rooms", identity.ID, "context", "messages.log"))
		if os.IsNotExist(err) {
			info, err = os.Stat(filepath.Join(home, "rooms", identity.ID, "room.json"))
		}
		if err != nil {
			return nil, err
		}
		store := stores[identity.Channel]
		if store == nil {
			store = newRoomStore(home, identity.Channel)
			stores[identity.Channel] = store
		}
		binding := [2]string{identity.Channel, identity.Source}
		base, ok := defaults[binding]
		if !ok {
			base, err = store.defaultSettings(identity.Source)
			if err != nil {
				return nil, err
			}
			defaults[binding] = base
		}
		settings, err := effectiveRoomSettings(base, record.Settings)
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", identity.ID, err)
		}
		rows, err := (&Inbox{rooms: store}).Read(identity.Source, identity.Conversation, 1)
		if err != nil {
			return nil, err
		}
		summary, err := summarizeRoom(home, identity, settings, info.ModTime().UTC(), rows)
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", identity.ID, err)
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].UpdatedAt.Equal(result[j].UpdatedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})
	return result, nil
}

func ReadRoom(ctx context.Context, home, id string) (RoomSummary, error) {
	if err := ctx.Err(); err != nil {
		return RoomSummary{}, err
	}
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return RoomSummary{}, err
	}
	store := newRoomStore(home, identity.Channel)
	settings, err := store.readSettings(id)
	if err != nil {
		return RoomSummary{}, err
	}
	rows, err := (&Inbox{rooms: store}).Read(identity.Source, identity.Conversation, 1)
	if err != nil {
		return RoomSummary{}, err
	}
	info, err := os.Stat(filepath.Join(home, "rooms", id, "context", "messages.log"))
	if os.IsNotExist(err) {
		info, err = os.Stat(filepath.Join(home, "rooms", id, "room.json"))
	}
	if err != nil {
		return RoomSummary{}, err
	}
	return summarizeRoom(home, identity, settings, info.ModTime().UTC(), rows)
}

func summarizeRoom(home string, identity RoomIdentity, settings config.RoomSettings, updated time.Time, rows []Message) (RoomSummary, error) {
	presentation, err := readPresentation(home, identity.ID)
	if err != nil {
		return RoomSummary{}, err
	}
	result := RoomSummary{DisplayName: cmp.Or(presentation.Name, identity.Conversation), Presentation: presentation, RoomIdentity: identity, Settings: settings, UpdatedAt: updated}
	if len(rows) == 0 {
		return result, nil
	}
	last := rows[len(rows)-1]
	if last.Time != nil {
		result.UpdatedAt = time.UnixMilli(*last.Time)
	}
	preview := last.Summary
	if preview == "" {
		preview = last.TextContent()
	}
	runes := []rune(preview)
	if len(runes) > 160 {
		preview = string(runes[:160]) + "…"
	}
	result.LastMessage = preview
	return result, nil
}

func ReadRoomMessages(ctx context.Context, home, id string, limit int) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return nil, err
	}
	store := newRoomStore(home, identity.Channel)
	return (&Inbox{rooms: store}).Read(identity.Source, identity.Conversation, limit)
}

func UpdateRoomSettings(ctx context.Context, home, id string, settings config.RoomSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return err
	}
	return newRoomStore(home, identity.Channel).writeSettings(id, settings)
}
