package messages

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	_ "modernc.org/sqlite"
)

const roomsSchemaVersion = 4

var (
	roomDBMu    sync.Mutex
	roomDBCache = map[string]*roomDB{}
)

type roomKey struct {
	channel, accountID string
	conversation       string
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
	Room            Room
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
	if err := initSchema(db, key); err != nil {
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

func InitRoomSchema(db *sql.DB) error { return initSchema(db, "") }

func initSchema(db *sql.DB, home string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='rooms')").Scan(&exists); err != nil {
		return err
	}
	if exists && version < 3 {
		return errors.New("请先离线迁移 rooms.db 再启动 AICat")
	}
	if version > roomsSchemaVersion {
		return fmt.Errorf("不支持的 rooms.db 版本: %d", version)
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS channel_accounts (
 channel_id TEXT NOT NULL,
 username TEXT,
 account_id TEXT NOT NULL,
 cursor TEXT NOT NULL DEFAULT '',
 icon TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(channel_id,account_id),
 UNIQUE(channel_id,username)
);
CREATE TABLE IF NOT EXISTS rooms (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	room_id           TEXT NOT NULL UNIQUE,
	channel_id        TEXT NOT NULL,
	account_id          TEXT NOT NULL,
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
	members_json      TEXT NOT NULL DEFAULT '[]',
	settings_json     TEXT NOT NULL DEFAULT '',
	runtime_json      TEXT NOT NULL DEFAULT '',
	UNIQUE(channel_id, account_id, conversation)
);
CREATE INDEX IF NOT EXISTS idx_rooms_direct_peer
	ON rooms(channel_id, account_id, registered, kind, peer_id)
	WHERE registered = 1 AND kind = 'direct' AND peer_id != '';
CREATE INDEX IF NOT EXISTS idx_rooms_list
	ON rooms(registered, updated_at_ms DESC, room_id ASC);
`
	if version == roomsSchemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if exists {
		if _, err = tx.Exec(`
ALTER TABLE channel_accounts RENAME TO old_accounts;
ALTER TABLE rooms RENAME TO old_rooms;
DROP INDEX IF EXISTS idx_rooms_direct_peer;
DROP INDEX IF EXISTS idx_rooms_list;`); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ddl); err != nil {
		return err
	}
	if exists {
		if _, err = tx.Exec(`
INSERT INTO channel_accounts(channel_id,username,account_id)
 SELECT channel_id,username,account_id FROM old_accounts;
INSERT INTO rooms
 SELECT r.id,r.room_id,r.channel_id,a.account_id,r.conversation,r.registered,r.kind,r.peer_id,
 r.name,r.avatar,r.last_message,r.last_message_type,r.message_bytes,r.created_at,r.updated_at_ms,
 r.members_json,r.settings_json,r.runtime_json
 FROM old_rooms r LEFT JOIN old_accounts a USING(channel_id,username);
DROP TABLE old_rooms;
DROP TABLE old_accounts;`); err != nil {
			return fmt.Errorf("迁移渠道账号失败，请检查重复账号或缺失的绑定: %w", err)
		}
	}
	if exists && home != "" {
		rows, err := tx.Query("SELECT channel_id,username FROM channel_accounts")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ch config.Channel
			if err := rows.Scan(&ch.ID, &ch.Username); err != nil {
				return err
			}
			dir := ch.StateDir(home)
			var state struct {
				Cursor string `json:"cursor"`
			}
			if err := readRegularJSON(filepath.Join(dir, "cursor.json"), &state, "无效游标状态"); err != nil && !os.IsNotExist(err) {
				return err
			}
			icon, _ := os.ReadFile(filepath.Join(dir, "icon"))
			if _, err = tx.Exec("UPDATE channel_accounts SET cursor=?,icon=? WHERE channel_id=? AND username=?", state.Cursor, string(icon), ch.ID, ch.Username); err != nil {
				return err
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", roomsSchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func decodeMembersJSON(raw string) []User {
	if raw == "" || raw == "[]" || raw == "{}" {
		return nil
	}
	var list []User
	if json.Unmarshal([]byte(raw), &list) == nil {
		return list
	}
	return nil
}

func (d *roomDB) resolveRoomID(channel, accountID, conversation string) (string, error) {
	if accountID == "" || conversation == "" {
		return "", nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	k := roomKey{channel: channel, accountID: accountID, conversation: conversation}
	if id, ok := d.idCache[k]; ok {
		return id, nil
	}
	var id string
	err := d.sql.QueryRow(`SELECT room_id FROM rooms WHERE channel_id = ? AND account_id = ? AND conversation = ?`, channel, accountID, conversation).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	d.idCache[k] = id
	return id, nil
}

func (d *roomDB) ensureRoomID(channel, accountID, conversation string) (string, error) {
	if channel == "" || accountID == "" || conversation == "" {
		return "", errors.New("无效 Room 标识")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	k := roomKey{channel: channel, accountID: accountID, conversation: conversation}
	if id, ok := d.idCache[k]; ok {
		return id, nil
	}
	candidate := newID()
	var id string
	err := d.sql.QueryRow(`
INSERT INTO rooms (room_id, channel_id, account_id, conversation, registered)
VALUES (?, ?, ?, ?, 0)
ON CONFLICT(channel_id, account_id, conversation) DO NOTHING
RETURNING room_id
`, candidate, channel, accountID, conversation).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = d.sql.QueryRow(`SELECT room_id FROM rooms WHERE channel_id = ? AND account_id = ? AND conversation = ?`, channel, accountID, conversation).Scan(&id)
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
		&row.ID, &row.Channel, &row.Username, &row.AccountID, &row.Conversation,
		&row.Room.Type, &row.Room.Name, &row.Room.Avatar,
		&row.LastMessage, &row.LastMessageType, &row.MessageBytes, &row.CreatedAt, &row.UpdatedAtMs,
		&membersJSON, &settingsJSON, &runtimeJSON,
	)
	if err != nil {
		return roomRow{}, err
	}
	row.Room.ID = row.Conversation
	row.Room.Members = decodeMembersJSON(membersJSON)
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

const roomUsername = `coalesce((select username from channel_accounts a where a.channel_id=rooms.channel_id and a.account_id=rooms.account_id),'')`
const roomSelectCols = `room_id, channel_id, ` + roomUsername + `, account_id, conversation, kind, name, avatar, last_message, last_message_type, message_bytes, created_at, updated_at_ms, members_json, settings_json, runtime_json`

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

func (d *roomDB) getRoom(id string) (Room, error) {
	if !config.ValidRoomID(id) {
		return Room{}, errors.New("无效 Room ID")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var (
		r           Room
		membersJSON string
	)
	err := d.sql.QueryRow(`SELECT conversation, kind, name, avatar, members_json FROM rooms WHERE room_id = ?`, id).
		Scan(&r.ID, &r.Type, &r.Name, &r.Avatar, &membersJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return Room{}, nil
	}
	if err != nil {
		return Room{}, err
	}
	r.Members = decodeMembersJSON(membersJSON)
	return r, nil
}

func (d *roomDB) upsertRooms(channel, accountID string, rooms []Room) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`
INSERT INTO rooms (room_id, channel_id, account_id, conversation, registered, kind, name, avatar, members_json)
VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?)
ON CONFLICT(channel_id, account_id, conversation) DO UPDATE SET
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
	for _, r := range rooms {
		membersJSON := "[]"
		if len(r.Members) > 0 {
			raw, err := json.Marshal(r.Members)
			if err != nil {
				return err
			}
			membersJSON = string(raw)
		}
		var id string
		if err := stmt.QueryRow(newID(), channel, accountID, r.ID, r.Type, r.Name, r.Avatar, membersJSON).Scan(&id); err != nil {
			return err
		}
		d.idCache[roomKey{channel: channel, accountID: accountID, conversation: r.ID}] = id
	}
	return tx.Commit()
}

func (d *roomDB) recordMessages(roomID, channel, accountID, conversation, recordedAt string, msgs []Message, fileBytes int64) error {
	nowMs := time.Now().UTC().UnixMilli()
	var (
		latestMs      int64
		latestMsg     string
		latestType    string
		hasPreview    bool
		candidatePeer string
	)
	for _, m := range msgs {
		ts := m.MsgTime
		if ts <= 0 {
			ts = nowMs
		}
		if !hasPreview || ts >= latestMs {
			latestMs = ts
			latestMsg = m.Preview()
			latestType = string(m.MsgType)
			hasPreview = true
		}
		if m.From != "" && m.From != accountID && !m.isInternal() {
			candidatePeer = m.From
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
	var kind string
	_ = tx.QueryRow(`SELECT kind FROM rooms WHERE channel_id = ? AND account_id = ? AND conversation = ?`, channel, accountID, conversation).Scan(&kind)
	directPeerID := ""
	if kind == "direct" && candidatePeer != "" {
		directPeerID = candidatePeer
	}
	var savedID string
	err = tx.QueryRow(`
INSERT INTO rooms (
	room_id, channel_id, account_id, conversation, registered, kind, peer_id,
	last_message, last_message_type, message_bytes, created_at, updated_at_ms
) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(channel_id, account_id, conversation) DO UPDATE SET
	registered = 1,
	peer_id = CASE WHEN rooms.kind = 'direct' AND excluded.peer_id != '' THEN excluded.peer_id ELSE rooms.peer_id END,
	created_at = CASE WHEN rooms.created_at != '' THEN rooms.created_at ELSE excluded.created_at END,
	message_bytes = CASE WHEN excluded.message_bytes > 0 THEN excluded.message_bytes ELSE rooms.message_bytes END,
	last_message = CASE WHEN excluded.updated_at_ms >= rooms.updated_at_ms OR rooms.message_bytes = 0 THEN excluded.last_message ELSE rooms.last_message END,
	last_message_type = CASE WHEN excluded.updated_at_ms >= rooms.updated_at_ms OR rooms.message_bytes = 0 THEN excluded.last_message_type ELSE rooms.last_message_type END,
	updated_at_ms = CASE
		WHEN excluded.updated_at_ms >= rooms.updated_at_ms THEN excluded.updated_at_ms
		ELSE rooms.updated_at_ms
	END
RETURNING room_id
`, roomID, channel, accountID, conversation, kind, directPeerID, latestMsg, latestType, fileBytes, recordedAt, latestMs).Scan(&savedID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.idCache[roomKey{channel: channel, accountID: accountID, conversation: conversation}] = savedID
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
	if record.ID != id || record.Channel == "" || record.AccountID == "" || record.Conversation == "" {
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

func (d *roomDB) findDirectRoom(ctx context.Context, channel, accountID, peerID string) (RoomIdentity, error) {
	if peerID == "" {
		return RoomIdentity{}, ErrNoDirectRoom
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.sql.QueryContext(ctx, `
SELECT room_id, channel_id, `+roomUsername+`, account_id, conversation, created_at
FROM rooms
WHERE channel_id = ? AND account_id = ? AND registered = 1 AND kind = 'direct' AND peer_id = ?
LIMIT 2
`, channel, accountID, peerID)
	if err != nil {
		return RoomIdentity{}, err
	}
	defer rows.Close()
	var matched []RoomIdentity
	for rows.Next() {
		var r RoomIdentity
		if err := rows.Scan(&r.ID, &r.Channel, &r.Username, &r.AccountID, &r.Conversation, &r.CreatedAt); err != nil {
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

func (d *roomDB) checkAccount(channel, username, actual, previous string, save func() error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO channel_accounts(channel_id,username,account_id) VALUES(?,?,?)
 ON CONFLICT(channel_id,account_id) DO UPDATE SET username=excluded.username
 WHERE channel_accounts.username IS NULL OR channel_accounts.username=?
 ON CONFLICT(channel_id,username) DO NOTHING`, channel, username, actual, previous); err != nil {
		return err
	}
	var stored string
	err = tx.QueryRow("SELECT account_id FROM channel_accounts WHERE channel_id=? AND username=?", channel, username).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("该渠道账号已添加，请勿重复添加")
	}
	if err != nil {
		return err
	}
	if stored != actual {
		return errors.New("消息服务或账号已变化，请单独添加新账号")
	}
	if save != nil {
		if err = save(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *roomDB) accountID(ch config.Channel) (string, error) {
	var id string
	err := d.sql.QueryRow("SELECT account_id FROM channel_accounts WHERE channel_id=? AND username=?", ch.ID, ch.Username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
