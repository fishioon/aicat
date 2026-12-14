package messages

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
)

var (
	roomCatalogMu sync.Mutex
	roomLogLocks  sync.Map
)

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func NewEventID() string { return "agent-" + newID() }

func digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func roomID(channel, source, conversation string) string {
	return digest([]byte(channel + "\x00" + source + "\x00" + conversation))
}

func prepareDir(dir string) error {
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return errors.New("Room 存储目录不可用")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := prepareDir(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return fileio.SyncDir(filepath.Dir(dir))
}

func writeJSON(file string, value any) error {
	if err := prepareDir(filepath.Dir(file)); err != nil {
		return err
	}
	return fileio.WriteJSONAtomic(file, value)
}

func readRegularJSON(file string, dst any, invalidMsg string) error {
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return errors.New(invalidMsg)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New(invalidMsg)
	}
	return nil
}

func appendJSONL(file string, records []*Record) error {
	dir := filepath.Dir(file)
	if err := prepareDir(dir); err != nil {
		return err
	}
	if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
		return errors.New("Room 日志必须是普通文件")
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	buf := make([]byte, 4096)
	for end > 0 {
		start := max(int64(0), end-int64(len(buf)))
		block := buf[:end-start]
		if _, err = f.ReadAt(block, start); err != nil {
			return err
		}
		if i := bytes.LastIndexByte(block, '\n'); i >= 0 {
			end = start + int64(i) + 1
			break
		}
		end = start
	}
	if err = f.Truncate(end); err != nil {
		return err
	}
	if _, err = f.Seek(end, io.SeekStart); err != nil {
		return err
	}
	for _, record := range records {
		line, err := json.Marshal(record.Event.Data)
		if err != nil {
			return err
		}
		record.Offset = end
		n, err := f.Write(append(line, '\n'))
		if err != nil {
			return err
		}
		end += int64(n)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return fileio.SyncDir(dir)
}

type roomStore struct {
	home, channel string
	logMu         *sync.Mutex
	tasks         *taskStore
}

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

func (s *roomStore) register(source, conversation, timestamp string) error {
	roomCatalogMu.Lock()
	defer roomCatalogMu.Unlock()
	id := roomID(s.channel, source, conversation)
	if _, err := RoomIdentityByID(s.home, id); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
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
	err := writeRoomRecord(s.home, RoomRecord{RoomIdentity: RoomIdentity{ID: id, Channel: s.channel, Source: source, Conversation: conversation, CreatedAt: timestamp}})
	if err != nil && mkdirErr == nil {
		return errors.Join(err, os.Remove(contextDir))
	}
	return err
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
		var m Message
		if json.Unmarshal(line, &m) == nil {
			result = append(result, m)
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

func (s *roomStore) summary(identity RoomIdentity, settings config.RoomSettings) (RoomSummary, error) {
	rows, err := s.readMessages(identity.Source, identity.Conversation, 1)
	if err != nil {
		return RoomSummary{}, err
	}
	dir := filepath.Join(s.home, "rooms", identity.ID)
	info, err := os.Stat(filepath.Join(dir, "context", "messages.log"))
	if os.IsNotExist(err) {
		info, err = os.Stat(filepath.Join(dir, "room.json"))
	}
	if err != nil {
		return RoomSummary{}, err
	}
	presentation, err := readPresentation(s.home, identity.ID)
	if err != nil {
		return RoomSummary{}, err
	}
	result := RoomSummary{DisplayName: cmp.Or(presentation.Name, identity.Conversation), Presentation: presentation, RoomIdentity: identity, Settings: settings, UpdatedAt: info.ModTime().UTC()}
	if len(rows) == 0 {
		return result, nil
	}
	result.MessageBytes = info.Size()
	last := rows[len(rows)-1]
	if last.Time != nil {
		result.UpdatedAt = time.UnixMilli(*last.Time)
	}
	preview := cmp.Or(last.Summary, last.TextContent())
	if runes := []rune(preview); len(runes) > 160 {
		preview = string(runes[:160]) + "…"
	}
	result.LastMessage = preview
	return result, nil
}

func readRoomRecord(home, id string) (RoomRecord, error) {
	if !config.ValidRoomID(id) {
		return RoomRecord{}, errors.New("无效 Room ID")
	}
	var record RoomRecord
	if err := readRegularJSON(filepath.Join(home, "rooms", id, "room.json"), &record, "Room 记录无效"); err != nil {
		return RoomRecord{}, err
	}
	if record.Version != roomRecordVersion || record.ID != id || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != id {
		return RoomRecord{}, errors.New("Room 记录无效")
	}
	return record, nil
}

func writeRoomRecord(home string, record RoomRecord) error {
	record.Version = roomRecordVersion
	if record.ID == "" || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != record.ID {
		return errors.New("Room 记录无效")
	}
	return writeJSON(filepath.Join(home, "rooms", record.ID, "room.json"), record)
}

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

func RoomIdentityByID(home, id string) (RoomIdentity, error) {
	record, err := readRoomRecord(home, id)
	return record.RoomIdentity, err
}

type queuedTask struct {
	batch string
	order uint64
	task  Task
	dir   string
}

type taskStore struct {
	sequence uint64
	mu       sync.RWMutex
	active   map[string]queuedTask
	recent   map[string][]Task
}

func newTaskStore() *taskStore {
	return &taskStore{active: map[string]queuedTask{}, recent: map[string][]Task{}}
}

func (s *taskStore) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = map[string]queuedTask{}
	s.recent = map[string][]Task{}
}

func (s *taskStore) save(items ...queuedTask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range items {
		if item.order == 0 {
			s.sequence++
			item.order = s.sequence
		}
		task := item.task
		if task.Status == "pending" || task.Status == "running" {
			s.active[task.ID] = item
		} else {
			delete(s.active, task.ID)
		}
		recent := slices.DeleteFunc(s.recent[task.Source], func(t Task) bool { return t.ID == task.ID })
		recent = append(recent, task)
		sort.Slice(recent, func(i, j int) bool {
			if recent[i].CreatedAt == recent[j].CreatedAt {
				return recent[i].ID < recent[j].ID
			}
			return recent[i].CreatedAt < recent[j].CreatedAt
		})
		if len(recent) > 50 {
			recent = recent[len(recent)-50:]
		}
		s.recent[task.Source] = recent
	}
}

func (s *taskStore) list(source string) []Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Task{}, s.recent[source]...)
}

func (s *taskStore) selectTasks(source, dir, status string) []queuedTask {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := []queuedTask{}
	for _, item := range s.active {
		if item.task.Source == source && item.task.Status == status && (dir == "" || item.dir == dir) {
			result = append(result, item)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].order < result[j].order })
	return result
}
