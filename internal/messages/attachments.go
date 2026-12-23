package messages

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
)

var ErrInvalidAttachment = errors.New("无效附件")

const (
	maxImageBytes = 10 << 20
	maxFileBytes  = 50 << 20
)

func SaveGeneratedImage(home string, room RoomIdentity, data []byte) (string, error) {
	name := "image-" + newID() + ".png"
	return name, fileio.ReplaceSynced(filepath.Join(home, "rooms", room.ID, name), data)
}

func validAttachmentName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}

func openRegularRootFile(root *os.Root, name string, maxBytes int64) (*os.File, os.FileInfo, error) {
	file, err := fileio.OpenRegular(root, name)
	if err != nil {
		if errors.Is(err, fileio.ErrNotRegular) {
			return nil, nil, ErrInvalidAttachment
		}
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || (maxBytes > 0 && info.Size() > maxBytes) {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, ErrInvalidAttachment
	}
	return file, info, nil
}

func cachedRoomMedia(root *os.Root, dir string, limit int64) (RoomMedia, error) {
	for _, path := range []string{"attachments", dir} {
		info, err := root.Lstat(path)
		if os.IsNotExist(err) {
			return RoomMedia{}, nil
		}
		if err != nil {
			return RoomMedia{}, err
		}
		if !info.IsDir() {
			return RoomMedia{}, ErrInvalidAttachment
		}
	}
	f, err := root.Open(dir)
	if err != nil {
		return RoomMedia{}, err
	}
	defer f.Close()
	names, err := f.Readdirnames(2)
	if errors.Is(err, io.EOF) {
		return RoomMedia{}, nil
	}
	if err != nil {
		return RoomMedia{}, err
	}
	if len(names) != 1 || !validAttachmentName(names[0]) {
		return RoomMedia{}, ErrInvalidAttachment
	}
	path := dir + "/" + names[0]
	file, _, err := openRegularRootFile(root, path, limit)
	if err != nil {
		return RoomMedia{}, err
	}
	defer file.Close()
	return RoomMedia{Status: "available", Path: path, Filename: names[0]}, nil
}

func storeRoomMedia(root *os.Root, dir, filename string, data []byte) (RoomMedia, error) {
	if !validAttachmentName(filename) {
		return RoomMedia{}, ErrInvalidAttachment
	}
	if err := root.MkdirAll(dir, 0700); err != nil {
		return RoomMedia{}, err
	}
	temp := "attachments/.download-" + newID()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return RoomMedia{}, err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		root.Remove(temp)
		return RoomMedia{}, err
	}
	target := dir + "/" + filename
	if err := root.Rename(temp, target); err != nil {
		root.Remove(temp)
		return RoomMedia{}, err
	}
	return RoomMedia{Status: "available", Path: target, Filename: filename}, nil
}

func (c *Channel) GetRoomMedia(ctx context.Context, room RoomIdentity, mediaID string) (RoomMedia, error) {
	if room.Channel != c.id || !config.ValidRoomID(room.ID) || strings.TrimSpace(mediaID) == "" || len(mediaID) > 1024 {
		return RoomMedia{}, errors.New("无效媒体引用")
	}
	roomDir := c.rooms.dirByID(room.ID)
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	msgtype, err := findRoomMediaType(ctx, roomDir, mediaID)
	if err != nil {
		return RoomMedia{}, err
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return RoomMedia{}, err
	}
	defer root.Close()
	dir := "attachments/" + digest([]byte(string(msgtype)+"\x00"+mediaID))
	limit := int64(maxFileBytes)
	if msgtype == TypeImage {
		limit = maxImageBytes
	}
	isPreview := func(name string) bool {
		return msgtype == TypeImage && strings.HasPrefix(name, "image-preview.")
	}
	originalDir := dir + "-original"
	lookup := func() (RoomMedia, error) {
		media, err := cachedRoomMedia(root, dir, limit)
		if err != nil || !isPreview(media.Filename) {
			return media, err
		}
		original, err := cachedRoomMedia(root, originalDir, limit)
		if err != nil || original.Status == "available" {
			return original, err
		}
		return media, nil
	}
	cached, err := lookup()
	if err != nil || cached.Status == "available" && !isPreview(cached.Filename) {
		return cached, err
	}
	c.mu.Lock()
	session := c.httpSession
	c.mu.Unlock()
	if session == nil || session.selfID != room.AccountID || !session.has("media") {
		if cached.Status == "available" {
			return cached, nil
		}
		return RoomMedia{Status: "unavailable"}, nil
	}
	data, filename, downloadErr := session.client.GetMedia(ctx, mediaID, limit)
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	cached, err = lookup()
	if err != nil {
		return RoomMedia{}, err
	}
	if cached.Status == "available" {
		if !isPreview(cached.Filename) || downloadErr != nil || isPreview(filename) {
			return cached, nil
		}
		return storeRoomMedia(root, originalDir, filename, data)
	}
	if downloadErr != nil {
		return RoomMedia{}, downloadErr
	}
	return storeRoomMedia(root, dir, filename, data)
}

func findRoomMediaType(ctx context.Context, roomDir, mediaID string) (MessageType, error) {
	var found MessageType
	err := scanRoomLog(ctx, roomDir, func(message Message) bool {
		if kind := message.Payload.findMediaType(message.MsgType, mediaID, 0); kind != "" {
			found = kind
			return false
		}
		if r := message.Relay; r != nil {
			if kind := r.Message.Payload.findMediaType(r.Message.MsgType, mediaID, 0); kind != "" {
				found = kind
				return false
			}
			for _, m := range r.Context {
				if kind := m.Payload.findMediaType(m.MsgType, mediaID, 0); kind != "" {
					found = kind
					return false
				}
			}
		}
		return true
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("Room 中没有这个媒体文件")
	}
	return found, nil
}

func openRoomFile(roomDir, relPath string, maxBytes int64) (*os.File, os.FileInfo, error) {
	if !fs.ValidPath(relPath) || relPath == "." ||
		strings.ContainsRune(relPath, '\\') || strings.ContainsFunc(relPath, unicode.IsControl) {
		return nil, nil, errors.New("文件路径必须是目标 Room 内的相对路径")
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return nil, nil, errors.New("无法打开目标 Room")
	}
	defer root.Close()
	input, info, err := openRegularRootFile(root, relPath, maxBytes)
	if err != nil {
		return nil, nil, errors.New("无法读取 Room 文件")
	}
	return input, info, nil
}
