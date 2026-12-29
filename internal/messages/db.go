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
	layout "github.com/fishioon/aicat/internal/home"
	_ "modernc.org/sqlite"
)

const roomsSchemaVersion = 7

var (
	roomDBMu    sync.Mutex
	roomDBCache = map[string]*roomDB{}
)

type roomDB struct {
	info  os.FileInfo
	sql   *sql.DB
	logMu sync.Mutex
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
	dbPath := layout.RoomDB(key)

	roomDBMu.Lock()
	defer roomDBMu.Unlock()

	if cached := roomDBCache[key]; cached != nil {
		if info, err := os.Stat(dbPath); err == nil && os.SameFile(cached.info, info) {
			return cached, nil
		}
		_ = cached.sql.Close()
		delete(roomDBCache, key)
	}

	if err := prepareDir(layout.State(key)); err != nil {
		return nil, err
	}
	// SQLite derives WAL and shared-memory permissions from the database at creation.
	file, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = errors.Join(file.Chmod(0600), file.Close()); err != nil {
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
	info, err := os.Stat(dbPath)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	handle := &roomDB{info: info, sql: db}
	roomDBCache[key] = handle
	return handle, nil
}

// CloseRoomDB releases the shared connection after all channels for home have stopped.
func CloseRoomDB(home string) error {
	key := filepath.Clean(home)
	roomDBMu.Lock()
	defer roomDBMu.Unlock()
	db := roomDBCache[key]
	if db == nil {
		return nil
	}
	delete(roomDBCache, key)
	return db.sql.Close()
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
	if exists && version < 5 {
		return errors.New("请先离线迁移 rooms.db 再启动 AICat")
	}
	if version > roomsSchemaVersion {
		return fmt.Errorf("不支持的 rooms.db 版本: %d", version)
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS channel_accounts (
 channel_id TEXT NOT NULL,
 account_id TEXT NOT NULL,
 plugin_id TEXT NOT NULL DEFAULT '',
 icon TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(channel_id,account_id)
);
CREATE TABLE IF NOT EXISTS channel_cursors (
 channel_id TEXT NOT NULL,
 account_id TEXT NOT NULL,
 source TEXT NOT NULL,
 cursor TEXT NOT NULL,
 PRIMARY KEY(channel_id,account_id,source)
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
	if version == 5 || version == 6 {
		if _, err = tx.Exec("ALTER TABLE channel_accounts RENAME TO legacy_accounts"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ddl); err != nil {
		return err
	}
	if version == 5 || version == 6 {
		if _, err = tx.Exec(`INSERT INTO channel_accounts(channel_id,account_id,plugin_id,icon)
 SELECT channel_id,account_id,plugin_id,icon FROM legacy_accounts;
 DROP TABLE legacy_accounts`); err != nil {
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

func (d *roomDB) roomID(channel, account, conversation string) (id, kind string, err error) {
	err = d.sql.QueryRow("SELECT room_id,kind FROM rooms WHERE channel_id=? AND account_id=? AND conversation=?", channel, account, conversation).Scan(&id, &kind)
	return
}

func (d *roomDB) ensureRoomID(channel, accountID, conversation string) (string, error) {
	return d.saveRoom(channel, accountID, Room{ID: conversation})
}

func (d *roomDB) saveRoom(channel, accountID string, room Room) (string, error) {
	if channel == "" || accountID == "" || room.ID == "" {
		return "", errors.New("无效 Room 标识")
	}
	members, err := json.Marshal(room.Members)
	if err != nil {
		return "", err
	}
	var id string
	err = d.sql.QueryRow(`
INSERT INTO rooms(room_id,channel_id,account_id,conversation,kind,name,avatar,members_json)
VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(channel_id,account_id,conversation) DO UPDATE SET
 kind=excluded.kind,name=excluded.name,avatar=excluded.avatar,members_json=excluded.members_json
WHERE excluded.kind != ''
RETURNING room_id`, newID(), channel, accountID, room.ID, room.Type, room.Name, room.Avatar, string(members)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id, _, err = d.roomID(channel, accountID, room.ID)
	}
	return id, err
}

func scanRoomRow(scanner interface{ Scan(...any) error }) (roomRow, error) {
	var (
		row          roomRow
		membersJSON  string
		settingsJSON string
		runtimeJSON  string
	)
	err := scanner.Scan(
		&row.ID, &row.Channel, &row.pluginID, &row.AccountID, &row.Conversation,
		&row.Room.Type, &row.Room.Name, &row.Room.Avatar,
		&row.LastMessage, &row.LastMessageType, &row.MessageBytes, &row.CreatedAt, &row.UpdatedAtMs,
		&membersJSON, &settingsJSON, &runtimeJSON,
	)
	if err != nil {
		return roomRow{}, err
	}
	row.kind = row.Room.Type
	row.Room.ID = row.Conversation
	row.Room.Members = decodeMembersJSON(membersJSON)
	if settingsJSON != "" {
		var s config.RoomOverrides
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

const roomAccounts = ` FROM rooms LEFT JOIN channel_accounts USING(channel_id,account_id)`
const roomFields = `SELECT room_id, channel_id, coalesce(plugin_id,''), account_id, conversation, kind, name, avatar, last_message, last_message_type, message_bytes, created_at, updated_at_ms, members_json, settings_json`
const roomSelect = roomFields + ", runtime_json" + roomAccounts
const roomSummaries = roomFields + ", '' AS runtime_json" + roomAccounts

func RoomIdentityByID(home, id string) (RoomIdentity, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return RoomIdentity{}, err
	}
	return db.identity(id)
}

func (db *roomDB) identity(id string) (RoomIdentity, error) {
	if !config.ValidRoomID(id) {
		return RoomIdentity{}, errors.New("无效 Room ID")
	}
	room := RoomIdentity{ID: id}
	err := db.sql.QueryRow("SELECT channel_id,account_id,conversation,created_at FROM rooms WHERE room_id=? AND registered=1", id).Scan(&room.Channel, &room.AccountID, &room.Conversation, &room.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RoomIdentity{}, os.ErrNotExist
	}
	return room, err
}

func (d *roomDB) getRegistered(id string) (roomRow, error) {
	if !config.ValidRoomID(id) {
		return roomRow{}, errors.New("无效 Room ID")
	}
	row, err := scanRoomRow(d.sql.QueryRow(roomSelect+` WHERE room_id = ? AND registered = 1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return roomRow{}, os.ErrNotExist
	}
	return row, err
}

func (d *roomDB) listRegistered(ctx context.Context) ([]roomRow, error) {
	rows, err := d.sql.QueryContext(ctx, roomSummaries+` WHERE registered = 1 ORDER BY updated_at_ms DESC, room_id ASC`)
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

func saveRoomRuntime(home, id string, state agent.SessionState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	db, err := openRoomDB(home)
	if err != nil {
		return err
	}
	return db.sql.QueryRow("UPDATE rooms SET runtime_json=? WHERE room_id=? AND registered=1 RETURNING room_id", string(raw), id).Scan(&id)
}

type storedRoom struct {
	id, kind, settings string
}

func (d *roomDB) recordMessages(room *storedRoom, channel, accountID, conversation string, msgs []Message, fileBytes int64) error {
	now := time.Now().UTC()
	var latest Message
	var peer string
	for i := range msgs {
		m := &msgs[i]
		ts := m.MsgTime
		if ts <= 0 {
			ts = now.UnixMilli()
		}
		if ts >= latest.MsgTime {
			latest = *m
			latest.MsgTime = ts
		}
		if m.From != "" && m.From != accountID && !m.isInternal() {
			peer = m.From
		}
	}
	if len(msgs) == 0 {
		latest.MsgTime = now.UnixMilli()
	}
	return d.sql.QueryRow(`
UPDATE rooms SET
 registered = 1,
 peer_id = CASE WHEN kind = 'direct' AND ?1 != '' THEN ?1 ELSE peer_id END,
 created_at = CASE WHEN created_at = '' THEN ?2 ELSE created_at END,
 message_bytes = CASE WHEN ?3 > 0 THEN ?3 ELSE message_bytes END,
 last_message = CASE WHEN ?4 >= updated_at_ms OR message_bytes = 0 THEN ?5 ELSE last_message END,
 last_message_type = CASE WHEN ?4 >= updated_at_ms OR message_bytes = 0 THEN ?6 ELSE last_message_type END,
 updated_at_ms = max(updated_at_ms, ?4)
WHERE room_id=?7 AND channel_id=?8 AND account_id=?9 AND conversation=?10
RETURNING kind,settings_json`, peer, now.Format(time.RFC3339Nano), fileBytes, latest.MsgTime, latest.Preview(), string(latest.MsgType),
		room.id, channel, accountID, conversation).Scan(&room.kind, &room.settings)
}

func editRoomSettings(home, id string, edit func(*RoomRecord) error) error {
	if !config.ValidRoomID(id) {
		return errors.New("无效 Room ID")
	}
	d, err := openRoomDB(home)
	if err != nil {
		return err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := scanRoomRow(tx.QueryRow(roomSelect+` WHERE room_id = ? AND registered = 1`, id))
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
	var settingsJSON string
	if record.Settings != nil {
		raw, err := json.Marshal(record.Settings)
		if err != nil {
			return err
		}
		settingsJSON = string(raw)
	}
	if _, err = tx.Exec("UPDATE rooms SET settings_json=? WHERE room_id=?", settingsJSON, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *roomDB) findDirectRoom(ctx context.Context, channel, accountID, peerID string) (RoomIdentity, error) {
	if peerID == "" {
		return RoomIdentity{}, ErrNoDirectRoom
	}
	rows, err := d.sql.QueryContext(ctx, `
SELECT room_id, channel_id, account_id, conversation, created_at`+roomAccounts+`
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
		if err := rows.Scan(&r.ID, &r.Channel, &r.AccountID, &r.Conversation, &r.CreatedAt); err != nil {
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

func (d *roomDB) updateAccount(ch config.Channel) error {
	_, err := d.sql.Exec(`INSERT INTO channel_accounts(channel_id,account_id,plugin_id) VALUES(?,?,?)
 ON CONFLICT(channel_id,account_id) DO UPDATE SET plugin_id=excluded.plugin_id`, ch.ID, ch.AccountID, ch.PluginID)
	return err
}
