package messages

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type RoomImage struct {
	Status   string `json:"status"`
	Path     string `json:"path,omitempty"`
	Filename string `json:"filename,omitempty"`
}

func availableRoomImage(id string) RoomImage {
	return RoomImage{Status: "available", Path: "attachments/" + id, Filename: filepath.Base(id)}
}

func (c *Channel) GetRoomImage(ctx context.Context, room RoomIdentity, mediaID string) (RoomImage, error) {
	if room.Channel != c.id || room.ID != roomID(c.id, room.Source, room.Conversation) ||
		strings.TrimSpace(mediaID) == "" || len(mediaID) > 1024 {
		return RoomImage{}, errors.New("无效图片引用")
	}
	roomDir := c.rooms.directory(room.Source, room.Conversation)
	refFile := filepath.Join(roomDir, "attachments", ".media-"+digest([]byte(mediaID))+".json")
	c.imageMu.Lock()
	defer c.imageMu.Unlock()
	if err := ctx.Err(); err != nil {
		return RoomImage{}, err
	}
	if raw, err := os.ReadFile(refFile); err == nil {
		var ref map[string]string
		if json.Unmarshal(raw, &ref) == nil && validAttachmentID(ref["attachment_id"]) {
			image := availableRoomImage(ref["attachment_id"])
			if root, err := os.OpenRoot(roomDir); err == nil {
				info, err := root.Lstat(image.Path)
				_ = root.Close()
				if err == nil && info.Mode().IsRegular() {
					return image, nil
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return RoomImage{}, err
	}
	if err := requireRoomImage(ctx, roomDir, mediaID); err != nil {
		return RoomImage{}, err
	}
	c.mu.Lock()
	account := c.account
	c.mu.Unlock()
	if account == nil || account.Source != room.Source || account.AttachmentDirectory == "" {
		return RoomImage{Status: "unavailable"}, nil
	}
	directory, err := os.MkdirTemp(account.AttachmentDirectory, ".pull-")
	if err != nil {
		return RoomImage{}, err
	}
	defer os.RemoveAll(directory)
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := account.GetImage(callCtx, mediaID, directory)
	if err != nil {
		return RoomImage{}, err
	}
	var staged *struct {
		Path   string `json:"path"`
		MD5Sum string `json:"md5sum"`
	}
	if err = json.Unmarshal(raw, &staged); err != nil {
		return RoomImage{}, errors.New("渠道返回无效图片附件")
	}
	if staged == nil {
		return RoomImage{Status: "unavailable"}, nil
	}
	attachment, err := newImageAttachment(staged.Path, staged.Path, staged.MD5Sum)
	if err != nil {
		return RoomImage{}, err
	}
	if err = attachment.store(directory, roomDir); err != nil {
		return RoomImage{}, err
	}
	if err = writeJSON(refFile, map[string]string{"attachment_id": attachment.id}); err != nil {
		return RoomImage{}, err
	}
	return availableRoomImage(attachment.id), nil
}

func requireRoomImage(ctx context.Context, roomDir, mediaID string) error {
	file, err := os.Open(filepath.Join(roomDir, "context", "messages.log"))
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return err
		}
		var message Message
		if json.Unmarshal(scanner.Bytes(), &message) == nil && imageMediaID(message) == mediaID {
			return nil
		}
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	return errors.New("Room 中没有这张图片")
}

func imageMediaID(message Message) string {
	if message.Type != "image" {
		return ""
	}
	var image struct {
		MediaID string `json:"media_id"`
	}
	if json.Unmarshal(message.Image, &image) != nil {
		return ""
	}
	return image.MediaID
}
