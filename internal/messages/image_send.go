package messages

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

type outboundImage struct {
	Path string `json:"path"`
}

func roomImagePath(roomDir string, raw json.RawMessage) (string, error) {
	var image outboundImage
	if json.Unmarshal(raw, &image) != nil || !fs.ValidPath(image.Path) || image.Path == "." ||
		strings.ContainsRune(image.Path, '\\') || strings.ContainsFunc(image.Path, unicode.IsControl) {
		return "", errors.New("图片路径必须是目标 Room 内的相对路径")
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return "", errors.New("无法打开目标 Room")
	}
	defer root.Close()
	input, err := root.OpenFile(image.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("无法读取 Room 图片")
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxImageBytes {
		return "", errors.New("图片必须是 10 MiB 以内的普通文件")
	}
	var header [512]byte
	n, err := io.ReadFull(input, header[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", errors.New("无法读取 Room 图片")
	}
	switch http.DetectContentType(header[:n]) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", errors.New("图片格式必须是 PNG、JPEG、GIF 或 WebP")
	}
	roomPath, err := filepath.Abs(roomDir)
	if err != nil {
		return "", errors.New("无法解析 Room 目录")
	}
	roomPath, err = filepath.EvalSymlinks(roomPath)
	if err != nil {
		return "", errors.New("无法解析 Room 目录")
	}
	file, err := filepath.EvalSymlinks(filepath.Join(roomPath, filepath.FromSlash(image.Path)))
	if err != nil {
		return "", errors.New("无法解析 Room 图片路径")
	}
	relative, err := filepath.Rel(roomPath, file)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errors.New("图片路径超出了目标 Room")
	}
	resolved, err := os.Stat(file)
	if err != nil || !os.SameFile(info, resolved) {
		return "", errors.New("Room 图片在校验时发生变化")
	}
	return file, nil
}
