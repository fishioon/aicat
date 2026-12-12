package messages

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type RoomMedia struct {
	Status   string `json:"status"`
	Path     string `json:"path,omitempty"`
	Filename string `json:"filename,omitempty"`
}

func availableRoomMedia(id string) RoomMedia {
	return RoomMedia{Status: "available", Path: "attachments/" + id, Filename: filepath.Base(id)}
}

func cachedRoomMedia(roomDir, refFile string) (RoomMedia, error) {
	raw, err := os.ReadFile(refFile)
	if os.IsNotExist(err) {
		return RoomMedia{}, nil
	}
	if err != nil {
		return RoomMedia{}, err
	}
	var ref map[string]string
	if json.Unmarshal(raw, &ref) != nil || !validAttachmentID(ref["attachment_id"]) {
		return RoomMedia{}, nil
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return RoomMedia{}, nil
	}
	defer root.Close()
	media := availableRoomMedia(ref["attachment_id"])
	info, err := root.Lstat(media.Path)
	if err == nil && info.Mode().IsRegular() {
		return media, nil
	}
	return RoomMedia{}, nil
}

func (c *Channel) GetRoomMedia(ctx context.Context, room RoomIdentity, mediaID string) (RoomMedia, error) {
	if room.Channel != c.id || room.ID != roomID(c.id, room.Source, room.Conversation) ||
		strings.TrimSpace(mediaID) == "" || len(mediaID) > 1024 {
		return RoomMedia{}, errors.New("无效媒体引用")
	}
	roomDir := c.rooms.directory(room.Source, room.Conversation)
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	msgtype, err := findRoomMediaType(ctx, roomDir, mediaID)
	if err != nil {
		return RoomMedia{}, err
	}
	refFile := filepath.Join(roomDir, "attachments", ".media-"+digest([]byte(msgtype+"\x00"+mediaID))+".json")
	if media, err := cachedRoomMedia(roomDir, refFile); err != nil || media.Status == "available" {
		return media, err
	}
	c.mu.Lock()
	account := c.account
	c.mu.Unlock()
	if account == nil || account.Source != room.Source || account.AttachmentDirectory == "" {
		return RoomMedia{Status: "unavailable"}, nil
	}
	directory, err := os.MkdirTemp(account.AttachmentDirectory, ".pull-")
	if err != nil {
		return RoomMedia{}, err
	}
	defer os.RemoveAll(directory)
	raw, err := account.GetMedia(ctx, room.Conversation, msgtype, mediaID, directory)
	if err != nil {
		return RoomMedia{}, err
	}
	var staged *struct {
		Path   string `json:"path"`
		MD5Sum string `json:"md5sum"`
	}
	if err = json.Unmarshal(raw, &staged); err != nil {
		return RoomMedia{}, errors.New("渠道返回无效附件")
	}
	if staged == nil {
		return RoomMedia{Status: "unavailable"}, nil
	}
	attachment, err := newImageAttachment(staged.Path, staged.Path, staged.MD5Sum)
	if err != nil {
		return RoomMedia{}, err
	}
	maxBytes := int64(maxFileBytes)
	if msgtype == "image" {
		maxBytes = maxImageBytes
	}
	c.imageMu.Lock()
	defer c.imageMu.Unlock()
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	if media, err := cachedRoomMedia(roomDir, refFile); err != nil || media.Status == "available" {
		return media, err
	}
	if err = attachment.storeWithLimit(directory, roomDir, maxBytes); err != nil {
		return RoomMedia{}, err
	}
	if err = writeJSON(refFile, map[string]string{"attachment_id": attachment.id}); err != nil {
		return RoomMedia{}, err
	}
	return availableRoomMedia(attachment.id), nil
}

func findRoomMediaType(ctx context.Context, roomDir, mediaID string) (string, error) {
	file, err := os.Open(filepath.Join(roomDir, "context", "messages.log"))
	if err != nil {
		return "", err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		var message Message
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			continue
		}
		if kind := messageMediaType(message, mediaID, 0); kind != "" {
			return kind, nil
		}
	}
	if err = scanner.Err(); err != nil {
		return "", err
	}
	return "", errors.New("Room 中没有这个媒体文件")
}

func mediaIDOf(message Message) string {
	var raw json.RawMessage
	switch message.Type {
	case "image":
		raw = message.Image
	case "file":
		raw = message.File
	case "voice":
		raw = message.Voice
	case "video":
		raw = message.Video
	case "emotion":
		raw = message.Emotion
	default:
		return ""
	}
	var body struct {
		MediaID string `json:"media_id"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	return body.MediaID
}

func imageMediaID(message Message) string {
	if message.Type != "image" {
		return ""
	}
	return mediaIDOf(message)
}

func messageMediaType(message Message, mediaID string, depth int) string {
	if depth > 32 {
		return ""
	}
	if mediaIDOf(message) == mediaID {
		return message.Type
	}
	for _, raw := range []json.RawMessage{message.ChatRecord, message.Mixed} {
		var container struct {
			Item []struct {
				Type    string `json:"type"`
				Content string `json:"content"`
			} `json:"item"`
		}
		if json.Unmarshal(raw, &container) != nil {
			continue
		}
		for _, item := range container.Item {
			kind := strings.ToLower(strings.TrimPrefix(item.Type, "ChatRecord"))
			content := json.RawMessage(item.Content)
			if !json.Valid(content) {
				continue
			}
			encoded, err := json.Marshal(map[string]any{"msgtype": kind, kind: content})
			if err != nil {
				continue
			}
			var nested Message
			if json.Unmarshal(encoded, &nested) != nil {
				continue
			}
			if found := messageMediaType(nested, mediaID, depth+1); found != "" {
				return found
			}
		}
	}
	return ""
}
