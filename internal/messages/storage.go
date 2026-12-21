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

var roomLogLocks sync.Map

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func NewEventID() string { return "agent-" + newID() }

func digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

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

func appendJSONL(file string, records []*Record) (int64, error) {
	dir := filepath.Dir(file)
	if err := prepareDir(dir); err != nil {
		return 0, err
	}
	if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
		return 0, errors.New("Room 日志必须是普通文件")
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	buf := make([]byte, 4096)
	for end > 0 {
		start := max(int64(0), end-int64(len(buf)))
		block := buf[:end-start]
		if _, err = f.ReadAt(block, start); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(block, '\n'); i >= 0 {
			end = start + int64(i) + 1
			break
		}
		end = start
	}
	if err = f.Truncate(end); err != nil {
		return 0, err
	}
	if _, err = f.Seek(end, io.SeekStart); err != nil {
		return 0, err
	}
	for _, record := range records {
		line, err := json.Marshal(record.Message)
		if err != nil {
			return 0, err
		}
		record.Offset = end
		n, err := f.Write(append(line, '\n'))
		if err != nil {
			return 0, err
		}
		end += int64(n)
	}
	if err = f.Sync(); err != nil {
		return 0, err
	}
	return end, fileio.SyncDir(dir)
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

func (s *roomStore) dirByID(id string) string {
	return filepath.Join(s.home, "rooms", id)
}

func (s *roomStore) resolveID(source, room string) (string, error) {
	db, err := openRoomDB(s.home)
	if err != nil {
		return "", err
	}
	return db.resolveRoomID(source, room)
}

func (s *roomStore) ensureID(source, room string) (string, error) {
	db, err := openRoomDB(s.home)
	if err != nil {
		return "", err
	}
	return db.ensureRoomID(s.channel, source, room)
}

func (s *roomStore) directory(source, room string) (string, error) {
	id, err := s.ensureID(source, room)
	if err != nil {
		return "", err
	}
	return s.dirByID(id), nil
}

func (s *roomStore) appendRoom(source, room string, records []*Record) (string, []*Record, error) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	db, err := openRoomDB(s.home)
	if err != nil {
		return "", nil, err
	}
	id, err := db.ensureRoomID(s.channel, source, room)
	if err != nil {
		return "", nil, err
	}
	fresh, err := db.filterUnseen(id, records)
	if err != nil {
		return "", nil, err
	}
	if len(fresh) == 0 {
		return id, nil, nil
	}
	size, err := appendJSONL(filepath.Join(s.dirByID(id), "context", "messages.log"), fresh)
	if err != nil {
		return "", nil, err
	}
	if err := db.recordMessages(id, s.channel, source, room, fresh[0].RecordedAt, fresh, size); err != nil {
		return "", nil, err
	}
	return id, fresh, nil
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
	id, err := s.resolveID(source, room)
	if err != nil || id == "" {
		return []Message{}, err
	}
	return readMessageLog(filepath.Join(s.dirByID(id), "context", "messages.log"), limit, nil)
}

func readMessageLog(path string, limit int, atMs *int64) ([]Message, error) {
	f, err := os.Open(path)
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
		if json.Unmarshal(line, &m) == nil && (atMs == nil || (m.Time != nil && *m.Time == *atMs)) {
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

func summaryFromRow(row roomRow, settings config.RoomSettings) RoomSummary {
	updatedAt := time.UnixMilli(row.UpdatedAtMs).UTC()
	if row.UpdatedAtMs == 0 && row.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, row.CreatedAt); err == nil {
			updatedAt = parsed.UTC()
		}
	}
	return RoomSummary{
		RoomIdentity:    row.RoomIdentity,
		MessageBytes:    row.MessageBytes,
		DisplayName:     cmp.Or(row.Presentation.Name, row.Conversation),
		Presentation:    row.Presentation,
		LastMessage:     row.LastMessage,
		LastMessageType: row.LastMessageType,
		UpdatedAt:       updatedAt,
		Settings:        settings,
	}
}

func readRoomRecord(home, id string) (RoomRecord, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return RoomRecord{}, err
	}
	row, err := db.getRegistered(id)
	if err != nil {
		return RoomRecord{}, err
	}
	return row.RoomRecord, nil
}

func updateRoomRecord(home, id string, edit func(*RoomRecord) error) error {
	db, err := openRoomDB(home)
	if err != nil {
		return err
	}
	return db.updateRecord(id, edit)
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
