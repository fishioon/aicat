package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/fileio"
)

const (
	maxImageBytes = 10 << 20
	maxFileBytes  = 50 << 20
)

var attachmentMD5 = regexp.MustCompile(`^[a-f0-9]{32}$`)

type imageAttachment struct{ name, id string }
type outboundFile struct {
	Path string `json:"path"`
}

func SaveGeneratedImage(home string, room RoomIdentity, data []byte) (string, error) {
	name := "image-" + newID() + ".png"
	return name, fileio.ReplaceSynced(filepath.Join(home, "rooms", room.ID, name), data)
}

func validAttachmentName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}

func validAttachmentID(id string) bool {
	md5sum, filename, nested := strings.Cut(id, "/")
	return nested && attachmentMD5.MatchString(md5sum) && validAttachmentName(filename)
}

func openRegularRootFile(root *os.Root, name string, maxBytes int64) (*os.File, os.FileInfo, error) {
	file, err := fileio.OpenRegular(root, name)
	if err != nil {
		if errors.Is(err, fileio.ErrNotRegular) {
			return nil, nil, channelhost.ErrInvalidAttachment
		}
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || (maxBytes > 0 && info.Size() > maxBytes) {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, channelhost.ErrInvalidAttachment
	}
	return file, info, nil
}

func normalizeImageAttachment(message *Message, directory string) (*imageAttachment, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(message.Image, &fields) != nil {
		return nil, nil
	}
	if _, exists := fields["attachment_id"]; exists {
		return nil, channelhost.ErrInvalidAttachment
	}
	rawName, exists := fields["path"]
	if !exists {
		return nil, nil
	}
	var name, md5sum string
	if directory == "" || message.Type != "image" || json.Unmarshal(rawName, &name) != nil || json.Unmarshal(fields["md5sum"], &md5sum) != nil {
		return nil, channelhost.ErrInvalidAttachment
	}
	filename := name
	if raw, ok := fields["filename"]; ok && json.Unmarshal(raw, &filename) != nil {
		return nil, channelhost.ErrInvalidAttachment
	}
	attachment, err := newImageAttachment(name, filename, md5sum)
	if err != nil {
		return nil, err
	}
	delete(fields, "path")
	fields["filename"], _ = json.Marshal(filename)
	fields["attachment_id"], _ = json.Marshal(attachment.id)
	message.Image, _ = json.Marshal(fields)
	message.MediaStatus = "available"
	return attachment, nil
}

func newImageAttachment(name, filename, md5sum string) (*imageAttachment, error) {
	if !validAttachmentName(name) || !validAttachmentName(filename) || !attachmentMD5.MatchString(md5sum) {
		return nil, channelhost.ErrInvalidAttachment
	}
	return &imageAttachment{name: name, id: md5sum + "/" + filename}, nil
}

func (a imageAttachment) store(directory, room string) error {
	return a.storeWithLimit(directory, room, maxImageBytes)
}

func (a imageAttachment) storeWithLimit(directory, room string, maxBytes int64) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	input, _, err := openRegularRootFile(root, a.name, maxBytes)
	if err != nil {
		return err
	}
	defer input.Close()
	if err = prepareDir(room); err != nil {
		return err
	}
	dest, err := os.OpenRoot(room)
	if err != nil {
		return err
	}
	defer dest.Close()
	target := "attachments/" + a.id
	parent := filepath.Dir(target)
	if err = dest.MkdirAll(parent, 0700); err != nil {
		return err
	}
	temp := "attachments/.image-" + newID()
	output, err := dest.OpenFile(temp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dest.Remove(temp)
	defer output.Close()
	n, err := io.Copy(output, io.LimitReader(input, maxBytes+1))
	if err != nil {
		return err
	}
	if n > maxBytes {
		return channelhost.ErrInvalidAttachment
	}
	if err = output.Sync(); err != nil {
		return err
	}
	if err = dest.Link(temp, target); errors.Is(err, os.ErrExist) {
		err = compareStoredImage(dest, target, output, n)
	}
	if err != nil {
		return err
	}
	return errors.Join(fileio.SyncDir(filepath.Join(room, parent)), fileio.SyncDir(filepath.Join(room, "attachments")), fileio.SyncDir(room))
}

func compareStoredImage(root *os.Root, target string, source *os.File, size int64) error {
	file, info, err := openRegularRootFile(root, target, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if info.Size() != size {
		return channelhost.ErrInvalidAttachment
	}
	stored, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.NewSectionReader(source, 0, size))
	if err != nil {
		return err
	}
	if !bytes.Equal(stored, data) {
		return channelhost.ErrInvalidAttachment
	}
	return nil
}

func roomImageForAgent(message Message) json.RawMessage {
	if message.Type != "image" {
		return message.Image
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(message.Image, &fields) != nil || fields == nil {
		return message.Image
	}
	delete(fields, "md5sum")
	var id string
	if message.MediaStatus == "available" && json.Unmarshal(fields["attachment_id"], &id) == nil && validAttachmentID(id) {
		fields["path"], _ = json.Marshal("attachments/" + id)
		if len(fields["filename"]) == 0 {
			fields["filename"], _ = json.Marshal(filepath.Base(id))
		}
	}
	if len(fields) == 0 {
		return nil
	}
	result, _ := json.Marshal(fields)
	return result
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
	if info, err := root.Lstat(media.Path); err == nil && info.Mode().IsRegular() {
		return media, nil
	}
	return RoomMedia{}, nil
}

type roomMediaSource struct {
	msgtype            string
	sourceConversation string
}

func (c *Channel) GetRoomMedia(ctx context.Context, room RoomIdentity, mediaID string) (RoomMedia, error) {
	if room.Channel != c.id || room.ID != roomID(c.id, room.Source, room.Conversation) || strings.TrimSpace(mediaID) == "" || len(mediaID) > 1024 {
		return RoomMedia{}, errors.New("无效媒体引用")
	}
	roomDir := c.rooms.directory(room.Source, room.Conversation)
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	src, err := findRoomMediaSource(ctx, roomDir, mediaID)
	if err != nil {
		return RoomMedia{}, err
	}
	msgtype := src.msgtype
	refFile := filepath.Join(roomDir, "attachments", ".media-"+digest([]byte(msgtype+"\x00"+mediaID))+".json")
	if media, err := cachedRoomMedia(roomDir, refFile); err != nil || media.Status == "available" {
		return media, err
	}
	if c.httpMode {
		return c.getHTTPMedia(ctx, room, msgtype, mediaID, roomDir, refFile)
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
	pullConversation := room.Conversation
	if src.sourceConversation != "" {
		pullConversation = src.sourceConversation
	}
	raw, err := account.GetMedia(ctx, pullConversation, msgtype, mediaID, directory)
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

func findRoomMediaSource(ctx context.Context, roomDir, mediaID string) (roomMediaSource, error) {
	var found roomMediaSource
	err := scanRoomLog(ctx, roomDir, func(message Message) bool {
		if kind := messageMediaType(message, mediaID, 0); kind != "" {
			found = roomMediaSource{msgtype: kind}
			return false
		}
		if r := message.Relay; r != nil {
			for _, m := range r.Messages {
				if kind := messageMediaType(m, mediaID, 0); kind != "" {
					found = roomMediaSource{msgtype: kind, sourceConversation: r.SourceConversation}
					return false
				}
			}
		}
		return true
	})
	if err != nil {
		return roomMediaSource{}, err
	}
	if found.msgtype == "" {
		return roomMediaSource{}, errors.New("Room 中没有这个媒体文件")
	}
	return found, nil
}

func mediaIDOf(message Message) string {
	rawByType := map[string]json.RawMessage{"image": message.Image, "file": message.File, "voice": message.Voice, "video": message.Video, "emotion": message.Emotion}
	raw := rawByType[message.Type]
	if len(raw) == 0 {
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
				Type    string          `json:"type"`
				Content json.RawMessage `json:"content"`
			} `json:"item"`
		}
		if json.Unmarshal(raw, &container) != nil {
			continue
		}
		for _, item := range container.Item {
			kind := strings.ToLower(strings.TrimPrefix(item.Type, "ChatRecord"))
			content := item.Content
			var asString string
			if json.Unmarshal(item.Content, &asString) == nil {
				content = json.RawMessage(asString)
			}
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

func openRoomFile(roomDir string, raw json.RawMessage, maxBytes int64) (*os.File, os.FileInfo, error) {
	var fileRequest outboundFile
	if json.Unmarshal(raw, &fileRequest) != nil || !fs.ValidPath(fileRequest.Path) || fileRequest.Path == "." ||
		strings.ContainsRune(fileRequest.Path, '\\') || strings.ContainsFunc(fileRequest.Path, unicode.IsControl) {
		return nil, nil, errors.New("文件路径必须是目标 Room 内的相对路径")
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return nil, nil, errors.New("无法打开目标 Room")
	}
	defer root.Close()
	input, info, err := openRegularRootFile(root, fileRequest.Path, maxBytes)
	if err != nil {
		return nil, nil, errors.New("无法读取 Room 文件")
	}
	return input, info, nil
}

func roomFilePath(roomDir string, raw json.RawMessage) (string, error) {
	var fileRequest outboundFile
	if err := json.Unmarshal(raw, &fileRequest); err != nil {
		return "", err
	}
	input, info, err := openRoomFile(roomDir, raw, 0)
	if err != nil {
		return "", err
	}
	defer input.Close()
	roomPath, err := filepath.Abs(roomDir)
	if err == nil {
		roomPath, err = filepath.EvalSymlinks(roomPath)
	}
	if err != nil {
		return "", errors.New("无法解析 Room 目录")
	}
	file, err := filepath.EvalSymlinks(filepath.Join(roomPath, filepath.FromSlash(fileRequest.Path)))
	if err != nil {
		return "", errors.New("无法解析 Room 文件路径")
	}
	if rel, err := filepath.Rel(roomPath, file); err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("文件路径超出了目标 Room")
	}
	if resolved, err := os.Stat(file); err != nil || !os.SameFile(info, resolved) {
		return "", errors.New("Room 文件在校验时发生变化")
	}
	return file, nil
}
