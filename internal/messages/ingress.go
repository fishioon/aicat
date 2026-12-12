package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func (s *Inbox) receiveAndDispatch(source, attachmentDirectory string, events []Event, d *Dispatcher, batch string) ([]Record, error) {
	s.ingressMu.Lock()
	defer s.ingressMu.Unlock()
	records := make([]Record, len(events))
	var rooms []string
	groups := make(map[string][]*Record)
	for i, event := range events {
		record, err := s.prepareRecord(source, attachmentDirectory, event, batch != "")
		if err != nil {
			return nil, err
		}
		records[i] = record
		if record.Status == "duplicate" {
			continue
		}
		room := event.Data.RoomID
		if groups[room] == nil {
			rooms = append(rooms, room)
		}
		groups[room] = append(groups[room], &records[i])
	}
	for _, room := range rooms {
		if err := s.rooms.appendRoom(source, room, groups[room]); err != nil {
			if batch == "" {
				return nil, fmt.Errorf("Room %s, message %s: %w", room, groups[room][0].Event.Data.ID, err)
			}
			slog.Warn("room message write failed", "channel", s.rooms.channel, "room", room, "count", len(groups[room]), "error", err)
			delete(groups, room)
			continue
		}
		if d != nil && slices.ContainsFunc(groups[room], func(record *Record) bool { return !record.Event.Data.Historical }) {
			snapshot, err := loadRoom(s.rooms.home, roomID(s.rooms.channel, source, room))
			d.enqueueRoom(groups[room], batch, &snapshot, err)
		}
	}
	if len(groups) != len(rooms) {
		records = slices.DeleteFunc(records, func(record Record) bool {
			return groups[record.Event.Data.RoomID] == nil
		})
	}
	return records, nil
}

func (s *Inbox) prepareRecord(source, attachmentDirectory string, incoming Event, direct bool) (Record, error) {
	if incoming.Source != source || incoming.Type != Received || incoming.Data.RoomID == "" || incoming.Data.Schedule != nil ||
		len(incoming.Data.ReplyTo) > 256 || (incoming.Data.ReplyTo != "" && incoming.Data.ReplyTo == incoming.Data.ID) {
		return Record{}, errors.New("无效入站消息")
	}
	if !direct {
		raw, err := json.Marshal(incoming)
		if err != nil || len(raw) > MaxEventBytes || incoming.SpecVersion != "1.0" || incoming.ContentType != "application/json" || incoming.ID == "" || incoming.Data.ID == "" || len(incoming.Data.Summary) > 8<<10 {
			return Record{}, errors.New("无效入站消息")
		}
		if incoming.Data.Time != nil && (*incoming.Data.Time < 0 || *incoming.Data.Time > 253402300799999) {
			return Record{}, errors.New("无效消息时间")
		}
	}
	stamp := time.Now().UTC()
	if incoming.Time != "" && (!direct || incoming.Data.Time == nil) {
		var err error
		stamp, err = time.Parse(time.RFC3339Nano, incoming.Time)
		if err != nil {
			return Record{}, errors.New("无效消息时间")
		}
	}
	attachment, err := normalizeImageAttachment(&incoming.Data, attachmentDirectory)
	if err != nil {
		return Record{}, err
	}
	if !direct {
		duplicate, err := s.findDuplicate(source, incoming)
		if err != nil {
			return Record{}, err
		}
		if duplicate != nil {
			return *duplicate, nil
		}
	}
	if incoming.Data.Time == nil {
		value := stamp.UnixMilli()
		incoming.Data.Time = &value
		incoming.Time = stamp.Format(time.RFC3339Nano)
	}
	if attachment != nil {
		if err = attachment.store(attachmentDirectory, s.rooms.directory(source, incoming.Data.RoomID)); err != nil {
			return Record{}, err
		}
	}
	return Record{ID: newID(), RecordedAt: time.Now().UTC().Format(time.RFC3339Nano), Event: incoming}, nil
}

func (s *Inbox) findDuplicate(source string, incoming Event) (*Record, error) {
	rows, err := s.rooms.readMessages(source, incoming.Data.RoomID, 200)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.ID == incoming.Data.ID {
			if incoming.Data.Time == nil {
				incoming.Data.Time = row.Time
			}
			incoming.Data.SenderRemark = row.SenderRemark
			candidateData := incoming.Data
			candidateData.Historical = row.Historical
			if row.Time == nil {
				candidateData.Time = nil
			}
			previous, _ := json.Marshal(row)
			candidate, _ := json.Marshal(candidateData)
			if string(previous) != string(candidate) {
				return nil, errors.New("入站消息 ID 内容冲突")
			}
			return &Record{ID: incoming.ID, Event: incoming, Status: "duplicate"}, nil
		}
	}
	return nil, nil
}

func (s *roomStore) readMessages(source, room string, limit int) ([]Message, error) {
	if room == "" || len(room) > 256 {
		return nil, errors.New("无效 Room")
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	f, err := os.Open(filepath.Join(s.directory(source, room), "context", "messages.log"))
	if os.IsNotExist(err) {
		return []Message{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	position := info.Size()
	lower := max(int64(0), position-(2<<20))
	blockSize := int64(4096)
	var pending []byte
	result := make([]Message, 0, limit)
	skipTail := true
	decode := func(line []byte) {
		var message Message
		if json.Unmarshal(line, &message) == nil {
			result = append(result, message)
		}
	}
	for position > lower && len(result) < limit {
		size := min(blockSize, position-lower)
		block := make([]byte, int(size)+len(pending))
		copy(block[size:], pending)
		position -= size
		if _, err = f.ReadAt(block[:size], position); err != nil {
			return nil, err
		}
		blockSize *= 2
		end := len(block)
		for end > 0 && len(result) < limit {
			index := bytes.LastIndexByte(block[:end], '\n')
			if index < 0 {
				break
			}
			if !skipTail {
				decode(block[index+1 : end])
			}
			skipTail = false
			end = index
		}
		if position == 0 && !skipTail && len(result) < limit {
			decode(block[:end])
		}
		pending = block[:end]
	}
	slices.Reverse(result)
	return result, nil
}

func (s *Inbox) Room(source, room string) (map[string]any, error) {
	rows, err := s.rooms.readMessages(source, room, 100)
	if err != nil {
		return nil, err
	}
	tasks := []Task{}
	for _, t := range s.rooms.tasks.list(source) {
		if t.Room == room {
			tasks = append(tasks, t)
		}
	}
	return map[string]any{"roomId": room, "messages": rows, "tasks": tasks}, nil
}
