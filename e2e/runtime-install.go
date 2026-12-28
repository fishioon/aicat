//go:build ignore

package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	store := channelplugin.New(os.Args[1])
	d, err := store.InstallSource(ctx, channelplugin.SourceRequest{Source: os.Args[2]}, func(channelplugin.Descriptor) error { return nil })
	if err != nil {
		panic(err)
	}
	m, err := store.Manifest(d.ID)
	if err != nil {
		panic(err)
	}
	ch := config.Channel{ID: m.ChannelID, PluginID: d.ID, AccountID: "runtime-user"}
	if err := config.SaveChannel(os.Args[1], ch, nil); err != nil {
		panic(err)
	}
	if err := config.SetExtensionEnabled(os.Args[1], ch.ExtensionID(), true); err != nil {
		panic(err)
	}
	if _, err := store.Resolve(d.ID); err != nil {
		panic(err)
	}
	json.NewEncoder(os.Stdout).Encode(d)
}
