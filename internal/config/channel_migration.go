package config

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/fishioon/aicat/internal/fileio"
	"go.yaml.in/yaml/v4"
	_ "modernc.org/sqlite"
)

// Only old configurations need to recover the platform ID from the v5 login index.
func migrateChannelKeys(home string, entries map[string]Extension) (bool, error) {
	for key, e := range entries {
		if e.Channel != nil && key != e.Channel.ExtensionID() {
			return true, migrateLegacyChannels(home)
		}
	}
	return false, nil
}

func migrateLegacyChannels(home string) error {
	var oldFiles []string
	err := updateSection(home, "extensions", func(exts *yaml.Node) error {
		var db *sql.DB
		path := filepath.Join(home, "rooms.db")
		if _, err := os.Stat(path); err == nil {
			u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
			db, err = sql.Open("sqlite", u.String())
			if err != nil {
				return err
			}
			defer db.Close()
			var found bool
			if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='channel_accounts')").Scan(&found); err != nil {
				return err
			}
			if !found {
				db = nil
			} else {
				var version int
				if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
					return err
				}
				if version != 5 && version != 6 {
					return fmt.Errorf("无法从 rooms.db 版本 %d 迁移账号", version)
				}
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		for i := 0; i < len(exts.Content); i += 2 {
			key, node := exts.Content[i], exts.Content[i+1]
			var entry Extension
			if err := node.Decode(&entry); err != nil {
				return err
			}
			ch := entry.Channel
			if ch == nil || key.Value == ch.ExtensionID() {
				continue
			}
			source := ch.PluginID
			if source == "" {
				source = "http@" + ch.ID
			}
			if !ValidChannelID(ch.ID) || ch.PluginID != "" && !ValidChannelID(ch.PluginID) || !ValidUsername(ch.Username) || ch.AccountID != "" || key.Value != source+":"+ch.Username {
				return fmt.Errorf("无效渠道配置 %s", key.Value)
			}
			old := filepath.Join(home, "credentials", "channels", source, fmt.Sprintf("%x.json", sha256.Sum256([]byte(ch.Username))))
			if db != nil {
				var count int
				err := db.QueryRow("SELECT count(*), coalesce(min(account_id),'') FROM channel_accounts WHERE channel_id=? AND plugin_id=? AND username=?", ch.ID, ch.PluginID, ch.Username).Scan(&count, &ch.AccountID)
				if err != nil {
					return err
				}
				if count > 1 {
					return errors.New("旧登录名对应多个平台账号，无法确定配置归属")
				}
			}
			if ch.PluginID == "wecom-local" {
				if settings := field(node, "settings"); settings != nil && ch.AccountID != "" {
					profiles := value(node, "profiles", yaml.MappingNode)
					profiles.Content = append(profiles.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ch.AccountID}, settings)
					removeField(node, "settings")
				}
				ch.Username, ch.AccountID = "", ""
			}
			if !ch.Valid() || field(exts, ch.ExtensionID()) != nil {
				return fmt.Errorf("无法安全迁移渠道 %s", key.Value)
			}
			if info, err := os.Lstat(old); err == nil && !info.Mode().IsRegular() {
				return errors.New("旧账号凭据不是普通文件")
			}
			if data, err := os.ReadFile(old); err == nil {
				dest := ch.CredentialPath(home)
				if prior, e := os.ReadFile(dest); os.IsNotExist(e) {
					if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
						return err
					}
					if err = fileio.WriteAtomic(dest, data); err != nil {
						return err
					}
				} else if e != nil {
					return e
				} else if !bytes.Equal(prior, data) {
					return errors.New("目标账号已有不同凭据")
				}
				oldFiles = append(oldFiles, old)
			} else if !os.IsNotExist(err) {
				return err
			}
			if err := field(node, "channel").Encode(ch); err != nil {
				return err
			}
			key.Value = ch.ExtensionID()
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range oldFiles {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
