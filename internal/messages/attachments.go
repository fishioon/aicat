package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"

	"github.com/fishioon/aicat/internal/channelhost"
)

const (
	maxImageBytes = 10 << 20
	maxFileBytes  = 50 << 20
)

var attachmentMD5 = regexp.MustCompile(`^[a-f0-9]{32}$`)
var legacyAttachmentID = regexp.MustCompile(`^(?:[a-f0-9]{32}|[a-f0-9]{64})\.[a-zA-Z0-9]+$`)

type imageAttachment struct {
	name, id string
}

func validAttachmentName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}

func validAttachmentID(id string) bool {
	md5sum, filename, nested := strings.Cut(id, "/")
	if nested {
		return attachmentMD5.MatchString(md5sum) && validAttachmentName(filename)
	}
	return legacyAttachmentID.MatchString(id)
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
	if directory == "" || message.Type != "image" ||
		json.Unmarshal(rawName, &name) != nil || json.Unmarshal(fields["md5sum"], &md5sum) != nil {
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

func (attachment imageAttachment) store(directory, room string) error {
	return attachment.storeWithLimit(directory, room, maxImageBytes)
}

func (attachment imageAttachment) storeWithLimit(directory, room string, maxBytes int64) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	input, err := root.OpenFile(attachment.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return channelhost.ErrInvalidAttachment
		}
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return channelhost.ErrInvalidAttachment
	}
	if err = prepareDir(room); err != nil {
		return err
	}
	dest, err := os.OpenRoot(room)
	if err != nil {
		return err
	}
	defer dest.Close()
	target := "attachments/" + attachment.id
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
	return errors.Join(syncDir(filepath.Join(room, parent)), syncDir(filepath.Join(room, "attachments")), syncDir(room))
}

func compareStoredImage(root *os.Root, target string, source *os.File, size int64) error {
	file, err := root.OpenFile(target, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return channelhost.ErrInvalidAttachment
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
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
	if message.MediaStatus == "available" &&
		json.Unmarshal(fields["attachment_id"], &id) == nil && validAttachmentID(id) {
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
