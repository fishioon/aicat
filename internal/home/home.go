// Package home defines the on-disk layout shared by all AICat services.
package home

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Config(root string) string      { return filepath.Join(root, "aicat.yaml") }
func State(root string) string       { return filepath.Join(root, "state") }
func Credentials(root string) string { return filepath.Join(root, "credentials") }
func Rooms(root string) string       { return filepath.Join(root, "rooms") }
func Plugins(root string) string     { return filepath.Join(root, "plugins") }
func Cache(root string) string       { return filepath.Join(root, "cache") }
func Logs(root string) string        { return filepath.Join(root, "logs") }
func Agents(root string) string      { return filepath.Join(root, "agents") }

func RoomDB(root string) string       { return filepath.Join(State(root), "rooms.db") }
func Usage(root string) string        { return filepath.Join(State(root), "usage.jsonl") }
func Models(root string) string       { return filepath.Join(State(root), "provider-models.json") }
func Prices(root string) string       { return filepath.Join(Cache(root), "model-prices.json") }
func Catalog(root string) string      { return filepath.Join(State(root), "channel-catalog.json") }
func Channels(root string) string     { return filepath.Join(State(root), "channels") }
func ProviderKeys(root string) string { return filepath.Join(Credentials(root), "providers.json") }
func MCPToken(root string) string     { return filepath.Join(Credentials(root), "mcp-token") }
func MCP(root string) string          { return filepath.Join(Credentials(root), "mcp") }
func CA(root string) string           { return filepath.Join(Credentials(root), "ca") }
func Tailnet(root string) string      { return filepath.Join(Credentials(root), "tailnet") }
func Account(root, id string) string  { return filepath.Join(Agents(root), id, "account") }
func Gateway(root, id string) string  { return filepath.Join(Agents(root), id, "gateway") }

func MessageFormat(root string) string { return filepath.Join(Cache(root), "message-format.md") }

// Check before creating identities or opening databases. Hidden OS metadata is harmless.
func Check(root string) error {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(root, e.Name())
		switch path {
		case Config(root):
			if e.Type().IsRegular() {
				continue
			}
		case Credentials(root), State(root), Rooms(root), Agents(root), Plugins(root), Cache(root), Logs(root):
			if e.IsDir() {
				continue
			}
		}
		return fmt.Errorf("AICat 数据目录包含未识别的项目 %s，请检查目录或停机运行 scripts/migrate-home", path)
	}
	return nil
}
