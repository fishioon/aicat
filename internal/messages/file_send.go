package messages

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/fishioon/aicat/internal/fileio"
)

type outboundFile struct {
	Path string `json:"path"`
}

func roomFilePath(roomDir string, raw json.RawMessage) (string, error) {
	var fileRequest outboundFile
	if json.Unmarshal(raw, &fileRequest) != nil || !fs.ValidPath(fileRequest.Path) || fileRequest.Path == "." ||
		strings.ContainsRune(fileRequest.Path, '\\') || strings.ContainsFunc(fileRequest.Path, unicode.IsControl) {
		return "", errors.New("文件路径必须是目标 Room 内的相对路径")
	}
	root, err := os.OpenRoot(roomDir)
	if err != nil {
		return "", errors.New("无法打开目标 Room")
	}
	defer root.Close()
	input, err := fileio.OpenRegular(root, fileRequest.Path)
	if err != nil {
		return "", errors.New("无法读取 Room 文件")
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("文件必须是可读取的普通文件")
	}
	roomPath, err := filepath.Abs(roomDir)
	if err != nil {
		return "", errors.New("无法解析 Room 目录")
	}
	roomPath, err = filepath.EvalSymlinks(roomPath)
	if err != nil {
		return "", errors.New("无法解析 Room 目录")
	}
	file, err := filepath.EvalSymlinks(filepath.Join(roomPath, filepath.FromSlash(fileRequest.Path)))
	if err != nil {
		return "", errors.New("无法解析 Room 文件路径")
	}
	relative, err := filepath.Rel(roomPath, file)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errors.New("文件路径超出了目标 Room")
	}
	resolved, err := os.Stat(file)
	if err != nil || !os.SameFile(info, resolved) {
		return "", errors.New("Room 文件在校验时发生变化")
	}
	return file, nil
}
