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

const roomsSchemaVersion = 3

var (
	roomDBMu    sync.Mutex
	roomDBCache = map[string]*roomDB{}
)

type roomKey struct {
	channel, username string
	conversation      string
}

type roomDB struct {
	mu      sync.Mutex
	path    string
	info    os.FileInfo
	sql     *sql.DB
	idCache map[roomKey]string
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
	if err := InitRoomSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0600)
	info, err := os.Stat(dbPath)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	handle := &roomDB{path: dbPath, info: info, sql: db, idCache: map[roomKey]string{}}
	roomDBCache[key] = handle
	return handle, nil
}

func InitRoomSchema(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='rooms')").Scan(&exists); err != nil {
		return err
	}
	if exists && version < roomsSchemaVersion {
		return errors.New("请先离线迁移 rooms.db 再启动 AICat")
	}
	if version > roomsSchemaVersion {
		return fmt.Errorf("不支持的 rooms.db 版本: %d", version)
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS channel_accounts (
 channel_id TEXT NOT NULL,
 username TEXT NOT NULL,
 account_id TEXT NOT NULL,
 PRIMARY KEY(channel_id,username)
);
CREATE TABLE IF NOT EXISTS rooms (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	room_id           TEXT NOT NULL UNIQUE,
	channel_id        TEXT NOT NULL,
	username          TEXT NOT NULL,
	conversation      TEXT NOT NULL,
	registered        INTEGER NOT NULL DEFAULT 0,
	kind              TEXT NOT NULL DEFAULT '',
	peer_id           TEXT NOT NULL DEFAULT '',
	name              TEXT NOT NULL DEFAULT '',
	avatar            TEXT NOT NULL DEFAULT '',
	last_message      TEXT NOT NULL DEFAULT '',
	last_message_type TEXT NOT NULL DEFAULT '',
	message_bytes     INTEGER NOT NULL DEFAULT 0,
	created_at        TEXT NOT NULL DEFAULT '',
	updated_at_ms     INTEGER NOT NULL DEFAULT 0,
	members_json      TEXT NOT NULL DEFAULT '{}',
	settings_json     TEXT NOT NULL DEFAULT '',
	runtime_json      TEXT NOT NULL DEFAULT '',
	UNIQUE(channel_id, username, conversation)
);
CREATE INDEX IF NOT EXISTS idx_rooms_direct_peer
	ON rooms(channel_id, username, registered, kind, peer_id)
	WHERE registered = 1 AND kind = 'direct' AND peer_id != '';
CREATE INDEX IF NOT EXISTS idx_rooms_list
	ON rooms(registered, updated_at_ms DESC, room_id ASC);
`
	if _, err := db.Exec(ddl); err != nil {
		return err
	}
	if version < roomsSchemaVersion {
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, roomsSchemaVersion)); err != nil {
			return err
		}
	}
	return nil
}

func previewOfMessage(m Message) string {
	preview := cmp.Or(strings.TrimSpace(m.Summary), strings.TrimSpace(m.TextContent()))
	if runes := []rune(preview); len(runes) > 160 {
		preview = string(runes[:160]) + "…"
	}
	return preview
}

func (d *roomDB) resolveRoomID(channel, username, conversation string) (string, error) {
	if username == "" || conversation == "" {
		return "", nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	k := roomKey{channel: channel, username: username, conversation: conversation}
	if id, ok := d.idCache[k]; ok {
		return id, nil
	}
	var id string
	err := d.sql.QueryRow(`SELECT room_id FROM rooms WHERE channel_id = ? AND username = ? AND conversation = ?`, channel, username, conversation).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	d.idCache[k] = id
	return id, nil
}

func (d *roomDB) ensureRoomID(channel, username, conversation string) (string, error) {
	if channel == "" || username == "" || conversation == "" {
		return "", errors.New("无效 Room 标识")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	k := roomKey{channel: channel, username: username, conversation: conversation}
	if id, ok := d.idCache[k]; ok {
		return id, nil
	}
	candidate := newID()
	var id string
	err := d.sql.QueryRow(`
INSERT INTO rooms (room_id, channel_id, username, conversation, registered)
VALUES (?, ?, ?, ?, 0)
ON CONFLICT(channel_id, username, conversation) DO NOTHING
RETURNING room_id
`, candidate, channel, username, conversation).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = d.sql.QueryRow(`SELECT room_id FROM rooms WHERE channel_id = ? AND username = ? AND conversation = ?`, channel, username, conversation).Scan(&id)
	}
	if err != nil {
		return "", err
	}
	d.idCache[k] = id
	return id, nil
}

func scanRoomRow(scanner interface{ Scan(...any) error }) (roomRow, error) {
	var (
		row          roomRow
		membersJSON  string
		settingsJSON string
		runtimeJSON  string
	)
	err := scanner.Scan(
		&row.ID, &row.Channel, &row.Username, &row.Conversation,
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

const roomSelectCols = `room_id, channel_id, username, conversation, kind, name, avatar, last_message, last_message_type, message_bytes, created_at, updated_at_ms, members_json, settings_json, runtime_json`

func (d *roomDB) getRegistered(id string) (roomRow, error) {
	if !config.ValidRoomID(id) {
		return roomRow{}, errors.New("无效 Room ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	row, err := scanRoomRow(d.sql.QueryRow(`SELECT `+roomSelectCols+` FROM rooms WHERE room_id = ? AND registered = 1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return roomRow{}, os.ErrNotExist
	}
	return row, err
}

func (d *roomDB) listRegistered(ctx context.Context) ([]roomRow, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.QueryContext(ctx, `SELECT `+roomSelectCols+` FROM rooms WHERE registered = 1 ORDER BY updated_at_ms DESC, room_id ASC`)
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
	err := d.sql.QueryRow(`SELECT conversation, kind, name, avatar, members_json FROM rooms WHERE room_id = ?`, id).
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

func (d *roomDB) upsertPresentations(channel, username string, rooms []RoomPresentation) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
INSERT INTO rooms (room_id, channel_id, username, conversation, registered, kind, name, avatar, members_json)
VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?)
ON CONFLICT(channel_id, username, conversation) DO UPDATE SET
	kind = CASE WHEN excluded.kind != '' THEN excluded.kind ELSE rooms.kind END,
	name = excluded.name,
	avatar = excluded.avatar,
	members_json = excluded.members_json
RETURNING room_id
`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range rooms {
		membersJSON := "{}"
		if len(p.Members) > 0 {
			raw, err := json.Marshal(p.Members)
			if err != nil {
				return err
			}
			membersJSON = string(raw)
		}
		var id string
		if err := stmt.QueryRow(newID(), channel, username, p.RoomID, p.Kind, p.Name, p.Avatar, membersJSON).Scan(&id); err != nil {
			return err
		}
		d.idCache[roomKey{channel: channel, username: username, conversation: p.RoomID}] = id
	}
	return tx.Commit()
}

func (d *roomDB) recordMessages(roomID, channel, username, conversation, recordedAt string, records []*Record, fileBytes int64) error {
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
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	kind := ""
	if directPeerID != "" {
		kind = "direct"
	}
	var savedID string
	err = tx.QueryRow(`
INSERT INTO rooms (
	room_id, channel_id, username, conversation, registered, kind, peer_id,
	last_message, last_message_type, message_bytes, created_at, updated_at_ms
) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(channel_id, username, conversation) DO UPDATE SET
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
RETURNING room_id
`, roomID, channel, username, conversation, kind, directPeerID, latestMsg, latestType, fileBytes, recordedAt, latestMs).Scan(&savedID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.idCache[roomKey{channel: channel, username: username, conversation: conversation}] = savedID
	return nil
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
	row, err := scanRoomRow(tx.QueryRow(`SELECT `+roomSelectCols+` FROM rooms WHERE room_id = ? AND registered = 1`, id))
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
	if record.ID != id || record.Channel == "" || record.Username == "" || record.Conversation == "" {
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
	if _, err := tx.Exec(`UPDATE rooms SET settings_json = ?, runtime_json = ? WHERE room_id = ?`, settingsJSON, runtimeJSON, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *roomDB) findDirectRoom(ctx context.Context, channel, username, peerID string) (RoomIdentity, error) {
	if peerID == "" {
		return RoomIdentity{}, ErrNoDirectRoom
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.QueryContext(ctx, `
SELECT room_id, channel_id, username, conversation, created_at
FROM rooms
WHERE channel_id = ? AND username = ? AND registered = 1 AND kind = 'direct' AND peer_id = ?
LIMIT 2
`, channel, username, peerID)
	if err != nil {
		return RoomIdentity{}, err
	}
	defer rows.Close()
	var matched []RoomIdentity
	for rows.Next() {
		var r RoomIdentity
		if err := rows.Scan(&r.ID, &r.Channel, &r.Username, &r.Conversation, &r.CreatedAt); err != nil {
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

func (d *roomDB) checkAccount(channel, username, actual string) error {
	var stored string
	err := d.sql.QueryRow(`INSERT INTO channel_accounts(channel_id, username, account_id) VALUES(?,?,?)
 ON CONFLICT(channel_id,username) DO UPDATE SET account_id=channel_accounts.account_id
 RETURNING account_id`, channel, username, actual).Scan(&stored)
	if err != nil {
		return err
	}
	if stored != actual {
		return errors.New("消息服务或账号已变化，请单独添加新账号")
	}
	return nil
}

func (d *roomDB) accountID(ch config.Channel) (string, error) {
	var id string
	err := d.sql.QueryRow("SELECT account_id FROM channel_accounts WHERE channel_id=? AND username=?", ch.ID, ch.Username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
