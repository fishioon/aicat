package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/provider"
)

type generateImageInput struct {
	Prompt string `json:"prompt" jsonschema:"Description of the image to generate."`
}

type generatedImage struct {
	Path string `json:"path" jsonschema:"PNG path relative to the current Room, ready for messages_send file.path."`
}

func addImageGeneration(server *builtinTools, home string, providers *provider.Store) {
	add(server, "images_generate", "Generate one image from a text prompt with netcat/gpt-image-2. Save the PNG in the current Room and return its path. Use messages_send with file.path to send it.", false, false, func(ctx context.Context, in generateImageInput) (generatedImage, error) {
		prompt := strings.TrimSpace(in.Prompt)
		if prompt == "" {
			return generatedImage{}, errors.New("请填写绘图描述")
		}
		headers := roomHeadersFromContext(ctx)
		room, err := messages.RoomIdentityByID(home, headers.Room)
		if err != nil || room.Channel != headers.Channel || room.Source != headers.Scope {
			return generatedImage{}, errors.New("当前 Room 上下文无效")
		}
		data, err := providers.GenerateImage(ctx, "netcat/gpt-image-2", prompt)
		if err != nil {
			return generatedImage{}, err
		}
		dir := filepath.Join(home, "rooms", room.ID)
		temp, err := os.CreateTemp(dir, ".image-*.tmp")
		if err != nil {
			return generatedImage{}, err
		}
		defer os.Remove(temp.Name())
		_, err = temp.Write(data)
		if err == nil {
			err = temp.Sync()
		}
		if err = errors.Join(err, temp.Close()); err != nil {
			return generatedImage{}, err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(temp.Name()), "."), ".tmp") + ".png"
		if err = os.Link(temp.Name(), filepath.Join(dir, name)); err != nil {
			return generatedImage{}, err
		}
		return generatedImage{Path: name}, nil
	})
}
