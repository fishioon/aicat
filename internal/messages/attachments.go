package messages

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
)

var ErrInvalidAttachment = errors.New("无效附件")

const (
	maxImageBytes = 10 << 20
	maxFileBytes  = 50 << 20
)

func openRoomRoot(dir string) (*os.Root, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, errors.New("无法打开目标 Room")
	}
	return os.OpenRoot(dir)
}

func roomOutput(dir string) (*os.Root, error) {
	root, err := openRoomRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("output", 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if info, err := root.Lstat("output"); err != nil || !info.IsDir() {
		return nil, errors.New("Room 输出目录不可用")
	}
	return root.OpenRoot("output")
}

func SaveGeneratedImage(home string, room RoomIdentity, data []byte) (string, error) {
	if !config.ValidRoomID(room.ID) {
		return "", ErrInvalidAttachment
	}
	output, err := roomOutput(filepath.Join(layout.Rooms(home), room.ID))
	if err != nil {
		return "", err
	}
	defer output.Close()
	name := "image-" + newID() + ".png"
	if err := writeRoomFile(output, name, data); err != nil {
		return "", err
	}
	return "output/" + name, nil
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
	file, info, err := openRegularRootFile(root, path, limit)
	if err != nil {
		return RoomMedia{}, err
	}
	defer file.Close()
	if info.Size() == 0 {
		return RoomMedia{}, ErrInvalidAttachment
	}
	if info.Size() > maxImageBytes {
		var header [512]byte
		if _, err = io.ReadFull(file, header[:]); err != nil || strings.HasPrefix(http.DetectContentType(header[:]), "image/") {
			return RoomMedia{}, ErrInvalidAttachment
		}
	}
	return RoomMedia{Status: "available", Path: path, Filename: names[0]}, nil
}

func storeRoomMedia(root *os.Root, dir, filename string, data []byte) (RoomMedia, error) {
	if !validAttachmentName(filename) {
		return RoomMedia{}, ErrInvalidAttachment
	}
	if err := root.MkdirAll(dir, 0700); err != nil {
		return RoomMedia{}, err
	}
	target := dir + "/" + filename
	if err := writeRoomFile(root, target, data); err != nil {
		return RoomMedia{}, err
	}
	return RoomMedia{Status: "available", Path: target, Filename: filename}, nil
}

func writeRoomFile(root *os.Root, target string, data []byte) error {
	temp := ".save-" + newID()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = root.Rename(temp, target)
	}
	if err != nil {
		root.Remove(temp)
	}
	return err
}

func (c *Channel) GetRoomMedia(ctx context.Context, room RoomIdentity, mediaID string) (RoomMedia, error) {
	if room.Channel != c.id || !config.ValidRoomID(room.ID) || strings.TrimSpace(mediaID) == "" || len(mediaID) > 4096 {
		return RoomMedia{}, errors.New("无效媒体引用")
	}
	roomDir := c.roomDir(room.ID)
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	root, err := openRoomRoot(roomDir)
	if err != nil {
		return RoomMedia{}, err
	}
	defer root.Close()
	dir := "attachments/" + digest([]byte(mediaID))
	limit := int64(maxFileBytes)
	isPreview := func(name string) bool {
		return strings.HasPrefix(name, "image-preview.")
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
	tmp := "attachments/.media-" + newID()
	if err := root.MkdirAll(tmp, 0700); err != nil {
		return RoomMedia{}, err
	}
	defer root.RemoveAll(tmp)
	output := ""
	if c.managed && session.has("local_media") {
		output, err = filepath.Abs(filepath.Join(roomDir, tmp))
		if err != nil {
			return RoomMedia{}, err
		}
	}
	data, filename, downloadErr := session.client.GetMedia(ctx, mediaID, output)
	if downloadErr == nil && output == "" {
		_, downloadErr = storeRoomMedia(root, tmp, filename, data)
	}
	var staged RoomMedia
	if downloadErr == nil {
		staged, downloadErr = cachedRoomMedia(root, tmp, limit)
		if staged.Status != "available" || staged.Filename != filename {
			downloadErr = ErrInvalidAttachment
		}
	}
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
		dir = originalDir
	}
	if downloadErr != nil {
		return RoomMedia{}, downloadErr
	}
	if err := root.Rename(tmp, dir); err != nil {
		return RoomMedia{}, err
	}
	staged.Path = dir + "/" + filename
	return staged, nil
}

func openRoomFile(roomDir, relPath string, maxBytes int64) (*os.File, os.FileInfo, error) {
	if !fs.ValidPath(relPath) || !filepath.IsLocal(relPath) || relPath == "." ||
		strings.ContainsRune(relPath, '\\') || strings.ContainsFunc(relPath, unicode.IsControl) {
		return nil, nil, errors.New("文件路径必须是目标 Room 内的相对路径")
	}
	root, err := openRoomRoot(roomDir)
	if err != nil {
		return nil, nil, errors.New("无法打开目标 Room")
	}
	defer root.Close()
	for dir := filepath.Dir(relPath); dir != "."; dir = filepath.Dir(dir) {
		if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
			return nil, nil, ErrInvalidAttachment
		}
	}
	input, info, err := openRegularRootFile(root, relPath, maxBytes)
	if err != nil {
		return nil, nil, errors.New("无法读取 Room 文件")
	}
	if info.Size() == 0 {
		input.Close()
		return nil, nil, ErrInvalidAttachment
	}
	return input, info, nil
}
