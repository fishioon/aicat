package messages

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	_ "modernc.org/sqlite"
)

const roomsSchemaVersion = 1

var (
	roomDBMu    sync.Mutex
	roomDBCache = map[string]*roomDB{}
)

type roomDB struct {
	mu   sync.Mutex
	path string
	info os.FileInfo
	sql  *sql.DB
}

type roomRow struct {
	RoomRecord
	Presentation    RoomPresentation
	LastMessage     string
	LastMessageType string
	MessageBytes    int64
	UpdatedAtMs     int64
}

func openRoomDB(home string) (*roomDB, error) {
	key := filepath.Clean(home)
	dbPath := filepath.Join(key, "rooms.db")

	roomDBMu.Lock()
	defer roomDBMu.Unlock()

	if cached := roomDBCache[key]; cached != nil {
		if info, err := os.Stat(dbPath); err == nil && os.SameFile(cached.info, info) {
			return cached, nil
		}
		_ = cached.sql.Close()
		delete(roomDBCache, key)
	}

	if err := prepareDir(key); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initRoomSchema(db, key); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0600)
	info, err := os.Stat(dbPath)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	handle := &roomDB{path: dbPath, info: info, sql: db}
	if err := handle.migrateLegacyRooms(key); err != nil {
		_ = db.Close()
		return nil, err
	}
	roomDBCache[key] = handle
	return handle, nil
}

func initRoomSchema(db *sql.DB, home string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > roomsSchemaVersion {
		return fmt.Errorf("不支持的 rooms.db 版本: %d", version)
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS rooms (
	id            TEXT PRIMARY KEY,
	channel       TEXT NOT NULL,
	source        TEXT NOT NULL,
	conversation  TEXT NOT NULL,
	registered    INTEGER NOT NULL DEFAULT 0,
	kind          TEXT NOT NULL DEFAULT '',
	peer_id       TEXT NOT NULL DEFAULT '',
	name          TEXT NOT NULL DEFAULT '',
	avatar        TEXT NOT NULL DEFAULT '',
	last_message  TEXT NOT NULL DEFAULT '',
	last_message_type TEXT NOT NULL DEFAULT '',
	message_bytes INTEGER NOT NULL DEFAULT 0,
	created_at    TEXT NOT NULL DEFAULT '',
	updated_at_ms INTEGER NOT NULL DEFAULT 0,
	members_json  TEXT NOT NULL DEFAULT '{}',
	settings_json TEXT NOT NULL DEFAULT '',
	runtime_json  TEXT NOT NULL DEFAULT '',
	UNIQUE(channel, source, conversation)
);
CREATE INDEX IF NOT EXISTS idx_rooms_direct_peer
	ON rooms(channel, source, registered, kind, peer_id)
	WHERE registered = 1 AND kind = 'direct' AND peer_id != '';
CREATE INDEX IF NOT EXISTS idx_rooms_list
	ON rooms(registered, updated_at_ms DESC, id ASC);
`
	if _, err := db.Exec(ddl); err != nil {
		return err
	}
	if version < roomsSchemaVersion {
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, roomsSchemaVersion)); err != nil {
			return err
		}
	}
	// This optional preview field keeps the database readable by older clients.
	var hasType bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('rooms') WHERE name = 'last_message_type')`).Scan(&hasType); err != nil {
		return err
	}
	if hasType {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`ALTER TABLE rooms ADD COLUMN last_message_type TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := backfillRoomPreviews(tx, home); err != nil {
		return err
	}
	return tx.Commit()
}

func backfillRoomPreviews(tx *sql.Tx, home string) error {
	rows, err := tx.Query(`SELECT id, updated_at_ms FROM rooms WHERE registered = 1 AND message_bytes > 0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var updated int64
		if err := rows.Scan(&id, &updated); err != nil {
			return err
		}
		if !config.ValidRoomID(id) {
			continue
		}
		// A late historical import can be at the log tail without being the latest message.
		log, err := readMessageLog(filepath.Join(home, "rooms", id, "context", "messages.log"), 1, &updated)
		if err != nil || len(log) == 0 {
			continue
		}
		if _, err := tx.Exec(`UPDATE rooms SET last_message = ?, last_message_type = ? WHERE id = ?`, previewOfMessage(log[0]), log[0].Type, id); err != nil {
			return err
		}
	}
	return rows.Err()
}

func previewOfMessage(m Message) string {
	preview := cmp.Or(strings.TrimSpace(m.Summary), strings.TrimSpace(m.TextContent()))
	if runes := []rune(preview); len(runes) > 160 {
		preview = string(runes[:160]) + "…"
	}
	return preview
}

func (d *roomDB) migrateLegacyRooms(home string) error {
	entries, err := os.ReadDir(filepath.Join(home, "rooms"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	type legacyItem struct {
		id              string
		roomFile        string
		presFile        string
		record          *RoomRecord
		presentation    *RoomPresentation
		peerID          string
		lastMessage     string
		lastMessageType string
		messageBytes    int64
		updatedAtMs     int64
		inferredKind    string
	}
	var items []legacyItem
	for _, entry := range entries {
		if !entry.IsDir() || !config.ValidRoomID(entry.Name()) {
			continue
		}
		dir := filepath.Join(home, "rooms", entry.Name())
		roomFile := filepath.Join(dir, "room.json")
		presFile := filepath.Join(dir, "presentation.json")
		hasRoom := false
		var rec RoomRecord
		if err := readRegularJSON(roomFile, &rec, "Room 记录无效"); err == nil {
			if rec.Version == roomRecordVersion && rec.ID == entry.Name() && rec.Channel != "" && rec.Source != "" && rec.Conversation != "" && roomID(rec.Channel, rec.Source, rec.Conversation) == rec.ID {
				hasRoom = true
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("迁移 Room %s: %w", entry.Name(), err)
		}
		hasPres := false
		var pres RoomPresentation
		if err := readRegularJSON(presFile, &pres, "会话展示信息无效"); err == nil {
			hasPres = true
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("迁移 Room %s 展示信息: %w", entry.Name(), err)
		}
		if !hasRoom && !hasPres {
			continue
		}
		item := legacyItem{id: entry.Name()}
		if hasRoom {
			item.roomFile, item.record = roomFile, &rec
			logPath := filepath.Join(dir, "context", "messages.log")
			if info, err := os.Stat(logPath); err == nil {
				item.messageBytes = info.Size()
				item.updatedAtMs = info.ModTime().UTC().UnixMilli()
			} else if info, err := os.Stat(roomFile); err == nil {
				item.updatedAtMs = info.ModTime().UTC().UnixMilli()
			}
			rows, err := newRoomStore(home, rec.Channel).readMessages(rec.Source, rec.Conversation, 200)
			if err == nil && len(rows) > 0 {
				last := rows[len(rows)-1]
				if last.Time != nil {
					item.updatedAtMs = *last.Time
				}
				item.lastMessage = previewOfMessage(last)
				item.lastMessageType = last.Type
				for i := len(rows) - 1; i >= 0; i-- {
					m := rows[i]
					if m.RoomType == "direct" && !m.Self && m.From != "" && m.Relay == nil && m.Schedule == nil {
						item.peerID = m.From
						item.inferredKind = "direct"
						break
					}
				}
			}
		}
		if hasPres {
			item.presFile, item.presentation = presFile, &pres
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil
	}

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, item := range items {
		if item.record == nil {
			continue
		}
		rec := item.record
		kind, name, avatar, membersJSON := item.inferredKind, "", "", "{}"
		if item.presentation != nil {
			if item.presentation.Kind != "" {
				kind = item.presentation.Kind
			}
			name, avatar = item.presentation.Name, item.presentation.Avatar
			if len(item.presentation.Members) > 0 {
				if raw, err := json.Marshal(item.presentation.Members); err == nil {
					membersJSON = string(raw)
				}
			}
		}
		settingsJSON, runtimeJSON := "", ""
		if rec.Settings != nil {
			if raw, err := json.Marshal(rec.Settings); err == nil {
				settingsJSON = string(raw)
			}
		}
		if rec.Runtime != nil {
			if raw, err := json.Marshal(rec.Runtime); err == nil {
				runtimeJSON = string(raw)
			}
		}
		if _, err := tx.Exec(`
INSERT INTO rooms (
	id, channel, source, conversation, registered, kind, peer_id,
	name, avatar, last_message, last_message_type, message_bytes, created_at, updated_at_ms,
	members_json, settings_json, runtime_json
) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	registered = 1,
	kind = CASE WHEN rooms.kind != '' THEN rooms.kind ELSE excluded.kind END,
	peer_id = CASE WHEN rooms.peer_id != '' THEN rooms.peer_id ELSE excluded.peer_id END,
	name = CASE WHEN rooms.name != '' THEN rooms.name ELSE excluded.name END,
	avatar = CASE WHEN rooms.avatar != '' THEN rooms.avatar ELSE excluded.avatar END,
	last_message = CASE WHEN rooms.message_bytes > 0 THEN rooms.last_message ELSE excluded.last_message END,
	last_message_type = CASE WHEN rooms.message_bytes > 0 THEN rooms.last_message_type ELSE excluded.last_message_type END,
	message_bytes = CASE WHEN rooms.message_bytes > 0 THEN rooms.message_bytes ELSE excluded.message_bytes END,
	created_at = CASE WHEN rooms.created_at != '' THEN rooms.created_at ELSE excluded.created_at END,
	updated_at_ms = CASE WHEN rooms.updated_at_ms > 0 THEN rooms.updated_at_ms ELSE excluded.updated_at_ms END,
	members_json = CASE WHEN rooms.members_json != '{}' THEN rooms.members_json ELSE excluded.members_json END,
	settings_json = CASE WHEN rooms.settings_json != '' THEN rooms.settings_json ELSE excluded.settings_json END,
	runtime_json = CASE WHEN rooms.runtime_json != '' THEN rooms.runtime_json ELSE excluded.runtime_json END
`, rec.ID, rec.Channel, rec.Source, rec.Conversation, kind, item.peerID,
			name, avatar, item.lastMessage, item.lastMessageType, item.messageBytes, rec.CreatedAt, item.updatedAtMs,
			membersJSON, settingsJSON, runtimeJSON); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	archiveRoot := filepath.Join(home, "state", "migrated-rooms")
	for _, item := range items {
		if item.record != nil {
			var count int
			if err := d.sql.QueryRow(`SELECT COUNT(1) FROM rooms WHERE id = ? AND registered = 1`, item.id).Scan(&count); err != nil || count != 1 {
				return fmt.Errorf("迁移校验失败: Room %s", item.id)
			}
		}
		for _, src := range []string{item.roomFile, item.presFile} {
			if src == "" {
				continue
			}
			dstDir := filepath.Join(archiveRoot, item.id)
			if err := prepareDir(dstDir); err != nil {
				continue
			}
			_ = os.Rename(src, filepath.Join(dstDir, filepath.Base(src)))
		}
	}
	return nil
}

func scanRoomRow(scanner interface{ Scan(...any) error }) (roomRow, error) {
	var (
		row          roomRow
		membersJSON  string
		settingsJSON string
		runtimeJSON  string
	)
	err := scanner.Scan(
		&row.ID, &row.Channel, &row.Source, &row.Conversation,
		&row.Presentation.Kind, &row.Presentation.Name, &row.Presentation.Avatar,
		&row.LastMessage, &row.LastMessageType, &row.MessageBytes, &row.CreatedAt, &row.UpdatedAtMs,
		&membersJSON, &settingsJSON, &runtimeJSON,
	)
	if err != nil {
		return roomRow{}, err
	}
	row.Version = roomRecordVersion
	row.Presentation.RoomID = row.Conversation
	if membersJSON != "" && membersJSON != "{}" {
		_ = json.Unmarshal([]byte(membersJSON), &row.Presentation.Members)
	}
	if settingsJSON != "" {
		var s roomOverrides
		if err := json.Unmarshal([]byte(settingsJSON), &s); err != nil {
			return roomRow{}, errors.New("Room 记录无效")
		}
		row.Settings = &s
	}
	if runtimeJSON != "" {
		var rt agent.SessionState
		if err := json.Unmarshal([]byte(runtimeJSON), &rt); err != nil {
			return roomRow{}, errors.New("Room 记录无效")
		}
		row.Runtime = &rt
	}
	return row, nil
}

const roomSelectCols = `id, channel, source, conversation, kind, name, avatar, last_message, last_message_type, message_bytes, created_at, updated_at_ms, members_json, settings_json, runtime_json`

func (d *roomDB) getRegistered(id string) (roomRow, error) {
	if !config.ValidRoomID(id) {
		return roomRow{}, errors.New("无效 Room ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	row, err := scanRoomRow(d.sql.QueryRow(`SELECT `+roomSelectCols+` FROM rooms WHERE id = ? AND registered = 1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return roomRow{}, os.ErrNotExist
	}
	return row, err
}

func (d *roomDB) listRegistered(ctx context.Context) ([]roomRow, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.QueryContext(ctx, `SELECT `+roomSelectCols+` FROM rooms WHERE registered = 1 ORDER BY updated_at_ms DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []roomRow
	for rows.Next() {
		row, err := scanRoomRow(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (d *roomDB) getPresentation(id string) (RoomPresentation, error) {
	if !config.ValidRoomID(id) {
		return RoomPresentation{}, errors.New("无效 Room ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var (
		p           RoomPresentation
		membersJSON string
	)
	err := d.sql.QueryRow(`SELECT conversation, kind, name, avatar, members_json FROM rooms WHERE id = ?`, id).
		Scan(&p.RoomID, &p.Kind, &p.Name, &p.Avatar, &membersJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return RoomPresentation{}, nil
	}
	if err != nil {
		return RoomPresentation{}, err
	}
	if membersJSON != "" && membersJSON != "{}" {
		_ = json.Unmarshal([]byte(membersJSON), &p.Members)
	}
	return p, nil
}

func (d *roomDB) upsertPresentations(channel, source string, rooms []RoomPresentation) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
INSERT INTO rooms (id, channel, source, conversation, registered, kind, name, avatar, members_json)
VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	kind = CASE WHEN excluded.kind != '' THEN excluded.kind ELSE rooms.kind END,
	name = excluded.name,
	avatar = excluded.avatar,
	members_json = excluded.members_json
`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range rooms {
		id := roomID(channel, source, p.RoomID)
		membersJSON := "{}"
		if len(p.Members) > 0 {
			raw, err := json.Marshal(p.Members)
			if err != nil {
				return err
			}
			membersJSON = string(raw)
		}
		if _, err := stmt.Exec(id, channel, source, p.RoomID, p.Kind, p.Name, p.Avatar, membersJSON); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *roomDB) recordMessages(channel, source, conversation, recordedAt string, records []*Record, fileBytes int64) error {
	id := roomID(channel, source, conversation)
	nowMs := time.Now().UTC().UnixMilli()
	var (
		latestMs     int64
		latestMsg    string
		latestType   string
		hasPreview   bool
		directPeerID string
	)
	for _, r := range records {
		m := r.Message
		ts := nowMs
		if m.Time != nil {
			ts = *m.Time
		}
		if !hasPreview || ts >= latestMs {
			latestMs = ts
			latestMsg = previewOfMessage(m)
			latestType = m.Type
			hasPreview = true
		}
		if m.RoomType == "direct" && !m.Self && m.From != "" && m.Relay == nil && m.Schedule == nil {
			directPeerID = m.From
		}
	}
	if !hasPreview {
		latestMs = nowMs
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sql.Exec(`
INSERT INTO rooms (
	id, channel, source, conversation, registered, kind, peer_id,
	last_message, last_message_type, message_bytes, created_at, updated_at_ms
) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	registered = 1,
	kind = CASE WHEN excluded.peer_id != '' THEN 'direct' ELSE rooms.kind END,
	peer_id = CASE WHEN excluded.peer_id != '' THEN excluded.peer_id ELSE rooms.peer_id END,
	created_at = CASE WHEN rooms.created_at != '' THEN rooms.created_at ELSE excluded.created_at END,
	message_bytes = CASE WHEN excluded.message_bytes > 0 THEN excluded.message_bytes ELSE rooms.message_bytes END,
	last_message = CASE WHEN excluded.updated_at_ms >= rooms.updated_at_ms OR rooms.message_bytes = 0 THEN excluded.last_message ELSE rooms.last_message END,
	last_message_type = CASE WHEN excluded.updated_at_ms >= rooms.updated_at_ms OR rooms.message_bytes = 0 THEN excluded.last_message_type ELSE rooms.last_message_type END,
	updated_at_ms = CASE
		WHEN excluded.updated_at_ms >= rooms.updated_at_ms THEN excluded.updated_at_ms
		ELSE rooms.updated_at_ms
	END
`, id, channel, source, conversation,
		func() string {
			if directPeerID != "" {
				return "direct"
			}
			return ""
		}(),
		directPeerID, latestMsg, latestType, fileBytes, recordedAt, latestMs)
	return err
}

func (d *roomDB) updateRecord(id string, edit func(*RoomRecord) error) error {
	if !config.ValidRoomID(id) {
		return errors.New("无效 Room ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := scanRoomRow(tx.QueryRow(`SELECT `+roomSelectCols+` FROM rooms WHERE id = ? AND registered = 1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return os.ErrNotExist
	}
	if err != nil {
		return err
	}
	record := row.RoomRecord
	if err := edit(&record); err != nil {
		return err
	}
	if record.ID != id || record.Channel == "" || record.Source == "" || record.Conversation == "" || roomID(record.Channel, record.Source, record.Conversation) != id {
		return errors.New("Room 记录无效")
	}
	settingsJSON, runtimeJSON := "", ""
	if record.Settings != nil {
		raw, err := json.Marshal(record.Settings)
		if err != nil {
			return err
		}
		settingsJSON = string(raw)
	}
	if record.Runtime != nil {
		raw, err := json.Marshal(record.Runtime)
		if err != nil {
			return err
		}
		runtimeJSON = string(raw)
	}
	if _, err := tx.Exec(`UPDATE rooms SET settings_json = ?, runtime_json = ? WHERE id = ?`, settingsJSON, runtimeJSON, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *roomDB) findDirectRoom(ctx context.Context, channel, source, peerID string) (RoomIdentity, error) {
	if peerID == "" {
		return RoomIdentity{}, ErrNoDirectRoom
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.QueryContext(ctx, `
SELECT id, channel, source, conversation, created_at
FROM rooms
WHERE channel = ? AND source = ? AND registered = 1 AND kind = 'direct' AND peer_id = ?
LIMIT 2
`, channel, source, peerID)
	if err != nil {
		return RoomIdentity{}, err
	}
	defer rows.Close()
	var matched []RoomIdentity
	for rows.Next() {
		var r RoomIdentity
		if err := rows.Scan(&r.ID, &r.Channel, &r.Source, &r.Conversation, &r.CreatedAt); err != nil {
			return RoomIdentity{}, err
		}
		matched = append(matched, r)
	}
	if err := rows.Err(); err != nil {
		return RoomIdentity{}, err
	}
	if len(matched) == 0 {
		return RoomIdentity{}, ErrNoDirectRoom
	}
	if len(matched) > 1 {
		return RoomIdentity{}, errors.New("发起人匹配到多个私聊会话，无法确定目标")
	}
	return matched[0], nil
}

func RoomSourceExists(home, channel, source string) (matched, used bool, err error) {
	db, err := openRoomDB(home)
	if err != nil {
		return false, false, err
	}
	err = db.sql.QueryRow(`SELECT EXISTS(SELECT 1 FROM rooms WHERE channel=? AND source=?), EXISTS(SELECT 1 FROM rooms WHERE channel=?)`, channel, source, channel).Scan(&matched, &used)
	return
}
