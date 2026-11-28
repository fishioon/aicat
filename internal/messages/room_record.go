package messages

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/fishioon/aicat/internal/config"
)

func (s *roomStore) writeRecord(record RoomRecord) error {
	record.Version = roomRecordVersion
	if record.ID == "" || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != record.ID {
		return errors.New("Room 记录无效")
	}
	if record.Settings != nil {
		settings, err := s.defaultSettings(record.Source)
		if err != nil {
			return err
		}
		applyRoomOverrides(&settings, *record.Settings)
		if err := settings.Validate(); err != nil {
			return err
		}
	}
	return writeJSON(filepath.Join(s.home, "rooms", record.ID, "room.json"), record)
}

func (s *roomStore) updateRecord(id string, edit func(*RoomRecord) error) (RoomRecord, error) {
	roomCatalogMu.Lock()
	defer roomCatalogMu.Unlock()
	record, err := readRoomRecord(s.home, id)
	if err != nil {
		return RoomRecord{}, err
	}
	if err = edit(&record); err != nil {
		return RoomRecord{}, err
	}
	if err = s.writeRecord(record); err != nil {
		return RoomRecord{}, err
	}
	return record, nil
}

func InitializeRoomStorage(home string) error {
	roomsDir := filepath.Join(home, "rooms")
	entries, err := os.ReadDir(roomsDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var archive string
	for _, entry := range entries {
		if !entry.IsDir() || !config.ValidRoomID(entry.Name()) {
			continue
		}
		dir := filepath.Join(roomsDir, entry.Name())
		stale, err := isObsoleteRoomDir(dir)
		if err != nil {
			return err
		}
		if !stale {
			continue
		}
		if archive == "" {
			archive, err = config.CreateRoomArchive(home)
			if err != nil {
				return err
			}
		}
		if err = os.Rename(dir, filepath.Join(archive, entry.Name())); err != nil {
			return err
		}
		if err = errors.Join(syncDir(archive), syncDir(roomsDir)); err != nil {
			return err
		}
	}
	return nil
}

func isObsoleteRoomDir(dir string) (bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "room.json"))
	if err == nil {
		var header struct {
			Version int `json:"version"`
		}
		if json.Unmarshal(raw, &header) == nil && header.Version < roomRecordVersion {
			return true, nil
		}
		return false, nil
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	if fileExists(filepath.Join(dir, "context", "messages.log")) {
		return true, nil
	}
	for _, name := range []string{"settings.json", "agent.json", "messages.jsonl", "read.json", "outbound", "deliveries", "tasks"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	return false, nil
}

func fileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
