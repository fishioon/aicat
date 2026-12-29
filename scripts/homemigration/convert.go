// Package homemigration converts a private, offline copy. Never import it in the application.
package homemigration

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/provider"
	"go.yaml.in/yaml/v4"
	_ "modernc.org/sqlite"
)

// CopyFS preserves symlinks but recreates files with default permissions.
func Copy(src, stage string, legacyRooms bool) error {
	if err := os.CopyFS(stage, os.DirFS(src)); err != nil {
		return err
	}
	return filepath.WalkDir(stage, func(path string, entry os.DirEntry, err error) error {
		if err != nil || path == stage {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		top, _, nested := strings.Cut(filepath.ToSlash(rel), "/")
		if entry.Type()&os.ModeSymlink != 0 {
			if !nested || (legacyRooms && top == "rooms") || top == "state" || top == "credentials" || top == "ca" || top == "mcp-credentials" || top == "tailnet" || top == "agents" {
				return fmt.Errorf("linked migration path: %s", rel)
			}
			return nil
		}
		info, err := os.Lstat(filepath.Join(src, rel))
		if err != nil {
			return err
		}
		perm := info.Mode().Perm()
		if top == "credentials" || top == "ca" || top == "mcp-credentials" || top == "tailnet" || top == "mcp-token" || top == "aicat.yaml" || strings.HasPrefix(top, "rooms.db") {
			perm = 0600
			if entry.IsDir() {
				perm = 0700
			}
		}
		if err = os.Chmod(path, perm); err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			return os.Chtimes(path, info.ModTime(), info.ModTime())
		}
		return nil
	})
}

func move(src, dst string) error {
	info, err := os.Lstat(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("linked source: %s", src)
	}
	if _, err = os.Lstat(dst); !os.IsNotExist(err) {
		return fmt.Errorf("migration conflict: %s", dst)
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func Convert(root string) error {
	for old, dst := range map[string]string{
		"ca":                         layout.CA(root),
		"mcp-token":                  layout.MCPToken(root),
		"mcp-credentials":            layout.MCP(root),
		"tailnet":                    layout.Tailnet(root),
		"provider-models.json":       layout.Models(root),
		"usage.jsonl":                layout.Usage(root),
		"channel-catalog.json":       layout.Catalog(root),
		"aicat.yaml.before-channels": filepath.Join(layout.State(root), "aicat.yaml.before-channels"),
		"codex":                      layout.Gateway(root, "codex"),
		"codex-account":              layout.Account(root, "codex"),
	} {
		if err := move(filepath.Join(root, old), dst); err != nil {
			return err
		}
	}
	if err := database(root); err != nil {
		return err
	}
	if err := agents(root); err != nil {
		return err
	}
	if err := providers(root); err != nil {
		return err
	}
	if err := layout.Check(root); err != nil {
		return err
	}
	_, err := provider.Open(root)
	return err
}

func database(root string) error {
	src, dst := filepath.Join(root, "rooms.db"), layout.RoomDB(root)
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	// Even a lone destination sidecar can belong to another database.
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(dst + suffix); !os.IsNotExist(err) {
			return fmt.Errorf("database conflict: %s", dst+suffix)
		}
		if err := move(src+suffix, dst+suffix); err != nil {
			return err
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(dst), RawQuery: "mode=rw"}
	if len(filepath.VolumeName(dst)) == 2 {
		u.Path = "/" + u.Path
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	return db.Close()
}

func agents(root string) error {
	plugins := channelplugin.New(root)
	for _, dir := range []string{"agent-sessions", "agent-sessions-alt"} {
		old := filepath.Join(root, dir)
		entries, err := os.ReadDir(old)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			id := e.Name()
			if !e.IsDir() || !config.ValidChannelID(id) {
				return fmt.Errorf("invalid Agent directory %s/%s", dir, id)
			}
			dst := layout.Account(root, id)
			// Registry agents used the alternate profile for gateway access. Fixed-API
			// agents used their primary profile for the gateway.
			spec, _ := agentcatalog.Lookup(id)
			if dir == "agent-sessions-alt" || spec.ModelAPI != "" {
				dst = layout.Gateway(root, id)
			} else if a, err := plugins.ResolveAgent(id); err == nil && a.ACP == nil && a.Agent.ModelAPI != "" {
				dst = layout.Gateway(root, id)
			}
			if err := move(filepath.Join(old, id), dst); err != nil {
				return err
			}
		}
		if err = os.Remove(old); err != nil {
			return err
		}
	}
	return nil
}

func providers(root string) error {
	src := filepath.Join(root, "providers.json")
	var old struct {
		Providers []struct {
			ID, Name, BaseURL, Key, Icon string
			Enabled                      *[]string
			Disabled                     []string
		}
	}
	if err := kit.ReadJSON(src, &old); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if old.Providers == nil {
		return errors.New("invalid providers.json")
	}
	data, err := os.ReadFile(layout.Config(root))
	if err != nil {
		return err
	}
	var fields map[string]yaml.Node
	if err = yaml.Load(data, &fields); err != nil {
		return err
	}
	if _, ok := fields["providers"]; ok {
		return errors.New("aicat.yaml already contains providers")
	}
	if _, err = os.Lstat(layout.ProviderKeys(root)); !os.IsNotExist(err) {
		return errors.New("credentials/providers.json already exists")
	}
	var models map[string]provider.ModelState
	if err = kit.ReadJSON(layout.Models(root), &models); err != nil && !os.IsNotExist(err) {
		return err
	}
	if models == nil {
		models = make(map[string]provider.ModelState)
	}
	var settings []config.Provider
	keys := map[string]provider.Credential{}
	for _, p := range old.Providers {
		row := config.Provider{ID: p.ID, Name: p.Name, BaseURL: p.BaseURL, Disabled: p.Disabled}
		if p.Key != "" {
			row.Credential = p.ID
			keys[p.ID] = provider.Credential{BaseURL: p.BaseURL, Key: p.Key}
		}
		list := models[p.ID]
		if p.Enabled != nil {
			if list.Models == nil {
				return fmt.Errorf("missing selection catalog for %s", p.ID)
			}
			row.Disabled = nil
			for _, m := range list.Models {
				if !slices.Contains(*p.Enabled, m.ID) {
					row.Disabled = append(row.Disabled, m.ID)
				}
			}
		}
		if p.Icon != "" {
			list.Icon = p.Icon
			models[p.ID] = list
		}
		settings = append(settings, row)
	}
	if len(keys) > 0 {
		if err = os.MkdirAll(layout.Credentials(root), 0700); err != nil {
			return err
		}
		if err = fileio.WriteJSONAtomic(layout.ProviderKeys(root), keys); err != nil {
			return err
		}
	}
	if len(models) > 0 {
		if err = os.MkdirAll(layout.State(root), 0700); err != nil {
			return err
		}
		if err = fileio.WriteJSONAtomic(layout.Models(root), models); err != nil {
			return err
		}
	}
	if err = config.SetProviders(root, settings); err != nil {
		return err
	}
	return os.Remove(src)
}
