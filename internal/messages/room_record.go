package messages

import (
	"errors"
	"path/filepath"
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
		if _, err := effectiveRoomSettings(settings, record.Settings); err != nil {
			return err
		}
	}
	return writeJSON(filepath.Join(s.home, "rooms", record.ID, "room.json"), record)
}

func (s *roomStore) updateRecord(id string, edit func(*RoomRecord) error) error {
	roomCatalogMu.Lock()
	defer roomCatalogMu.Unlock()
	record, err := readRoomRecord(s.home, id)
	if err != nil {
		return err
	}
	if err = edit(&record); err != nil {
		return err
	}
	return s.writeRecord(record)
}
