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
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
)

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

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

func appendJSONL(file string, msgs []Message, commit func(int64) error) (err error) {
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
	size := end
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
	if end != size {
		if err = f.Truncate(end); err != nil {
			return err
		}
		if _, err = f.Seek(end, io.SeekStart); err != nil {
			return err
		}
	}
	start := end
	defer func() {
		if err != nil {
			err = errors.Join(err, f.Truncate(start), f.Sync())
		}
	}()
	enc := json.NewEncoder(f)
	for i := range msgs {
		if err = enc.Encode(&msgs[i]); err != nil {
			return err
		}
	}
	if end, err = f.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if start == 0 {
		if err = fileio.SyncDir(dir); err != nil {
			return err
		}
	}
	return commit(end)
}

func (c *Channel) roomDir(id string) string {
	return filepath.Join(layout.Rooms(c.home), id)
}

func (c *Channel) appendRoom(accountID, conv, id string, msgs []Message) (storedRoom, error) {
	room := storedRoom{id: id}
	db, err := openRoomDB(c.home)
	if err != nil {
		return room, err
	}
	db.logMu.Lock()
	defer db.logMu.Unlock()
	if room.id == "" {
		room.id, err = db.ensureRoomID(c.id, accountID, conv)
		if err != nil {
			return room, err
		}
	}
	err = appendJSONL(filepath.Join(c.roomDir(room.id), "context", "messages.log"), msgs, func(size int64) error {
		return db.recordMessages(&room, c.id, accountID, conv, msgs, size)
	})
	return room, err
}

func readMessageLog(path string, limit int) ([]Message, error) {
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

func summaryFromRow(row roomRow, settings config.RoomSettings) RoomSummary {
	updatedAt := time.UnixMilli(row.UpdatedAtMs).UTC()
	if row.UpdatedAtMs == 0 && row.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, row.CreatedAt); err == nil {
			updatedAt = parsed.UTC()
		}
	}
	return RoomSummary{
		RoomIdentity:  row.RoomIdentity,
		AgentOverride: row.Settings != nil && row.Settings.Agent != nil,
		ModelOverride: row.Settings != nil && row.Settings.ModelAgent == settings.Agent && row.Settings.Model != nil,

		MessageBytes:    row.MessageBytes,
		DisplayName:     cmp.Or(row.Room.Name, row.Conversation),
		Room:            row.Room.RoomProfile,
		LastMessage:     row.LastMessage,
		LastMessageType: row.LastMessageType,
		UpdatedAt:       updatedAt,
		Settings:        settings,
	}
}

func readRoomRow(home, id string) (roomRow, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return roomRow{}, err
	}
	return db.getRegistered(id)
}
