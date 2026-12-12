package messages

import (
	"errors"
	"path/filepath"
)

func writeRoomRecord(home string, record RoomRecord) error {
	record.Version = roomRecordVersion
	if record.ID == "" || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != record.ID {
		return errors.New("Room 记录无效")
	}
	return writeJSON(filepath.Join(home, "rooms", record.ID, "room.json"), record)
}

// Callers validate the fields they own. Runtime writes leave settings untouched.
func updateRoomRecord(home, id string, edit func(*RoomRecord) error) error {
	roomCatalogMu.Lock()
	defer roomCatalogMu.Unlock()
	record, err := readRoomRecord(home, id)
	if err != nil {
		return err
	}
	if err = edit(&record); err != nil {
		return err
	}
	return writeRoomRecord(home, record)
}
