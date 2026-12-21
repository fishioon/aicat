// Command migrate-rooms converts a stopped AICat home into a separate, verified copy.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
	"gopkg.in/yaml.v3"
)

type binding struct {
	Old          string         `yaml:"old_channel"`
	Source       string         `yaml:"source"`
	Channel      config.Channel `yaml:"channel"`
	Me           string         `yaml:"me_id"`
	State        string         `yaml:"state_dir"`
	Cursor       string         `yaml:"cursor_file"`
	PasswordFile string         `yaml:"password_file"`
}

type document = map[string]any

func main() {
	home := flag.String("home", "", "stopped source home")
	output := flag.String("out", "", "new sibling directory")
	file := flag.String("accounts", "", "verified account mapping (YAML)")
	flag.Parse()
	if *home == "" || *output == "" || *file == "" {
		flag.Usage()
		os.Exit(2)
	}
	var accounts []binding
	data, err := os.ReadFile(*file)
	if err != nil {
		log.Fatal(err)
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err = decoder.Decode(&accounts); err != nil {
		log.Fatal(err)
	}
	if err = migrate(*home, *output, accounts); err != nil {
		log.Fatal(err)
	}
}

func migrate(home, out string, accounts []binding) error {
	home, err := filepath.Abs(home)
	if err != nil {
		return err
	}
	out, err = filepath.Abs(out)
	if err != nil {
		return err
	}
	if filepath.Dir(home) != filepath.Dir(out) {
		return errors.New("output must be a sibling of the source")
	}
	if _, err = os.Lstat(out); !os.IsNotExist(err) {
		return fmt.Errorf("output unavailable: %s", out)
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".aicat-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = os.CopyFS(stage, os.DirFS(home)); err != nil {
		return err
	}
	// CopyFS uses default permissions. Restore private files and keep writes inside the copy.
	if err = filepath.WalkDir(stage, func(path string, entry os.DirEntry, err error) error {
		if err != nil || path == stage {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			switch top {
			case "aicat.yaml", "rooms.db", "rooms.db-shm", "rooms.db-wal", "rooms.db-journal", "state", "credentials", "rooms":
				return fmt.Errorf("linked migration path: %s", rel)
			}
			return nil
		}
		info, err := os.Stat(filepath.Join(home, rel))
		if err != nil {
			return err
		}
		return os.Chmod(path, info.Mode().Perm())
	}); err != nil {
		return err
	}
	oldPlugins, plugins := filepath.Join(stage, "extensions"), filepath.Join(stage, "plugins")
	if _, err = os.Stat(oldPlugins); err == nil {
		if _, err = os.Lstat(plugins); !os.IsNotExist(err) {
			return errors.New("plugin directory conflict")
		}
		if err = os.Rename(oldPlugins, plugins); err != nil {
			return err
		}
	}
	if err = convert(stage, accounts); err != nil {
		return err
	}
	return os.Rename(stage, out)
}

func convert(home string, accounts []binding) error {
	file := filepath.Join(home, "aicat.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var cfg document
	if err = yaml.Unmarshal(data, &cfg); err != nil {
		return err
	}
	exts, _ := cfg["extensions"].(document)
	if exts == nil {
		exts = document{}
		cfg["extensions"] = exts
	}
	path := filepath.Join(home, "rooms.db")
	if _, err = os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return fmt.Errorf("unexpected source version %d", version)
	}
	_, err = db.Exec("ALTER TABLE rooms RENAME TO legacy_rooms; DROP INDEX IF EXISTS idx_rooms_direct_peer; DROP INDEX IF EXISTS idx_rooms_list; DROP TABLE IF EXISTS seen_messages")
	if err != nil {
		return err
	}
	if err = messages.InitRoomSchema(db); err != nil {
		return err
	}
	oldID, preview := "id", "''"
	if version == 2 {
		oldID, preview = "room_id", "last_message_type"
	}
	ids := map[string]string{}
	used := map[string]bool{}
	for _, a := range accounts {
		ch := a.Channel
		if !config.ValidChannelID(a.Old) || !config.ValidChannelID(ch.ID) || !config.ValidUsername(ch.Username) || strings.TrimSpace(a.Me) == "" || a.Source == "" || used[a.Old] || exts[ch.Key()] != nil {
			return fmt.Errorf("invalid or conflicting mapping %q / %q", a.Old, ch.Username)
		}
		used[a.Old] = true
		if _, err = db.Exec("INSERT INTO channel_accounts VALUES(?,?,?)", ch.ID, ch.Username, a.Me); err != nil {
			return err
		}
		if err = moveAccount(home, exts, a); err != nil {
			return fmt.Errorf("%s: %w", a.Old, err)
		}
		rows, err := db.Query("SELECT "+oldID+",registered FROM legacy_rooms WHERE channel=? AND source=?", a.Old, a.Source)
		if err != nil {
			return err
		}
		type room struct {
			id         string
			registered bool
		}
		var list []room
		for rows.Next() {
			var r room
			if err = rows.Scan(&r.id, &r.registered); err != nil {
				return err
			}
			list = append(list, r)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, r := range list {
			old := r.id
			if (len(old) != 64 && !config.ValidRoomID(old)) || strings.Trim(old, "0123456789abcdef") != "" {
				return fmt.Errorf("invalid room %s", old)
			}
			var b [16]byte
			rand.Read(b[:])
			id := fmt.Sprintf("%x", b)
			_, err = db.Exec(`INSERT INTO rooms SELECT NULL,?,?,?,conversation,registered,kind,peer_id,name,avatar,last_message,`+preview+`,message_bytes,created_at,updated_at_ms,members_json,settings_json,runtime_json FROM legacy_rooms WHERE `+oldID+"=?", id, ch.ID, ch.Username, old)
			if err != nil {
				return err
			}
			from, to := filepath.Join(home, "rooms", old), filepath.Join(home, "rooms", id)
			if _, err = os.Lstat(to); !os.IsNotExist(err) {
				return fmt.Errorf("room directory conflict: %s", id)
			}
			if err = os.Rename(from, to); err != nil && (r.registered || !os.IsNotExist(err)) {
				return err
			}
			ids[old] = id
		}
	}
	var missing int
	if err = db.QueryRow("SELECT count(*) FROM legacy_rooms").Scan(&missing); err != nil {
		return err
	}
	if len(ids) != missing {
		return fmt.Errorf("mapped %d of %d rooms, check channel/source", len(ids), missing)
	}
	if httpChannels, ok := cfg["httpChannels"].([]any); ok {
		for _, v := range httpChannels {
			entry, _ := v.(document)
			id, _ := entry["id"].(string)
			if !used[id] {
				return fmt.Errorf("unmapped HTTP account %s", id)
			}
		}
		delete(cfg, "httpChannels")
	}
	schedules, _ := cfg["schedules"].(document)
	next := document{}
	for key, v := range schedules {
		item, _ := v.(document)
		old, _ := item["roomId"].(string)
		id := ids[old]
		if id == "" || !strings.HasPrefix(key, old+"/") {
			return fmt.Errorf("unresolved schedule %s", key)
		}
		item["roomId"] = id
		next[id+key[len(old):]] = item
	}
	if len(next) != 0 {
		cfg["schedules"] = next
	}
	data, err = yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = os.Chmod(file, 0600); err != nil {
		return err
	}
	if err = os.WriteFile(file, data, 0600); err != nil {
		return err
	}
	if _, err = config.Load(home); err != nil {
		return err
	}
	if _, err = db.Exec("DROP TABLE legacy_rooms"); err != nil {
		return err
	}
	var check string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errors.New(check)
	}
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	if err = db.Close(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(home, "room-id-map.json"), ids)
}

func writeJSON(path string, v any) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return fmt.Errorf("conflict at %s", path)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func moveAccount(home string, exts document, a binding) error {
	ch := a.Channel
	old, _ := exts[a.Old].(document)
	settings, _ := old["settings"].(document)
	if settings == nil {
		settings = document{}
	}
	for _, path := range []string{a.Cursor, a.State} {
		if path != "" && (!filepath.IsLocal(path) || !strings.HasPrefix(filepath.ToSlash(filepath.Clean(path)), "state/")) {
			return fmt.Errorf("invalid state path %q", path)
		}
	}
	if a.State == "" {
		if _, err := os.Stat(filepath.Join(home, "state", a.Old)); !os.IsNotExist(err) {
			return errors.New("state_dir required for existing account state")
		}
	}
	state := ch.StateDir(home)
	if _, err := os.Lstat(state); !os.IsNotExist(err) {
		return fmt.Errorf("state conflict: %s", state)
	}
	if a.State != "" {
		if err := os.MkdirAll(filepath.Dir(state), 0700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(home, a.State), state); err != nil {
			return err
		}
	}
	if a.Cursor != "" {
		path := filepath.Join(home, a.Cursor)
		if a.State != "" && strings.HasPrefix(a.Cursor, a.State+"/") {
			path = filepath.Join(state, strings.TrimPrefix(a.Cursor, a.State+"/"))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var cur struct{ Cursor, Position string }
		if err = json.Unmarshal(data, &cur); err != nil {
			return err
		}
		if cur.Cursor == "" {
			cur.Cursor = cur.Position
		}
		if cur.Cursor == "" {
			return fmt.Errorf("missing cursor: %s", path)
		}
		if err = os.Remove(path); err != nil {
			return err
		}
		if err = writeJSON(filepath.Join(state, "cursor.json"), map[string]string{"cursor": cur.Cursor}); err != nil {
			return err
		}
	}
	files, err := os.ReadDir(state)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, file := range files {
		name := file.Name()
		if !strings.HasPrefix(name, "cursor-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(state, name))
		if err != nil {
			return err
		}
		var cur struct{ Cursor, Position string }
		if err = json.Unmarshal(data, &cur); err != nil {
			return err
		}
		if cur.Position != "" || cur.Cursor != "" {
			return fmt.Errorf("unmapped cursor %s", name)
		}
	}
	var credentials messages.AccountConfig
	for _, name := range []string{a.Old, "http/" + a.Old} {
		path := filepath.Join(home, "credentials", name+".json")
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if name == a.Old {
			if err = json.Unmarshal(data, &credentials); err != nil {
				return err
			}
		} else {
			var b struct{ ChannelID, Username, AccountID, Password string }
			if err = json.Unmarshal(data, &b); err != nil {
				return err
			}
			if b.ChannelID != ch.ID || b.Username != ch.Username || b.AccountID != a.Me {
				return errors.New("stored identity mismatch")
			}
			credentials.Secret = b.Password
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	if ch.Endpoint != "" {
		settings = nil
		credentials.Values = nil
		if a.PasswordFile != "" {
			data, err := os.ReadFile(a.PasswordFile)
			if err != nil {
				return err
			}
			credentials.Secret = strings.TrimRight(string(data), "\r\n")
		}
	} else {
		if id, _ := settings["accountId"].(string); id != "" && id != a.Me {
			return errors.New("platform account mismatch")
		}
		for _, key := range []string{"accountId", "signingKeyVersion", "username"} {
			delete(settings, key)
			delete(credentials.Values, key)
		}
		if ch.ID == "xchat" {
			old := filepath.Join(state, fmt.Sprintf("oauth-%x.json", sha256.Sum256([]byte(a.Me))))
			data, err := os.ReadFile(old)
			if err == nil {
				var oauth document
				if err = json.Unmarshal(data, &oauth); err != nil {
					return err
				}
				if oauth["accountId"] != a.Me {
					return errors.New("OAuth account mismatch")
				}
				if err = writeJSON(filepath.Join(state, "oauth.json"), oauth); err != nil {
					return err
				}
				if err = os.Remove(old); err != nil {
					return err
				}
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if ch.ID == "wecom-local" {
			if ch.Username != "local" {
				return errors.New("expected username local")
			}
			if key := credentials.Values["key"]; key != nil {
				if err := writeJSON(filepath.Join(state, "account.json"), document{"accountId": a.Me, "key": key, "dataDir": settings["dataDir"]}); err != nil {
					return err
				}
			}
			settings = nil
			credentials.Values = nil
		}
	}
	if err := writeJSON(ch.CredentialPath(home), credentials); err != nil {
		return err
	}
	enabled, _ := old["enabled"].(bool)
	ext := document{"channel": ch, "enabled": enabled}
	if len(settings) > 0 {
		ext["settings"] = settings
	}
	delete(exts, a.Old)
	exts[ch.Key()] = ext
	return nil
}
