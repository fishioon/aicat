//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if len(os.Args) != 3 {
		panic("usage: install-plugin-e2e HOME PLUGIN_ID")
	}
	store := channelplugin.New(os.Args[1])
	id := os.Args[2]
	if err := store.Install(ctx, id); err != nil {
		panic(err)
	}
	plugin, err := store.Resolve(id)
	if err != nil {
		panic(err)
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"entry": plugin.Entry})
}
