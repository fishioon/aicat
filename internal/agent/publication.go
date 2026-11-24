package agent

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/config"
)

type Publication struct {
	Directory string `json:"publish_dir"`
	URL       string `json:"publish_url"`
}

func (r *Runner) RoomPublication(roomID string) (Publication, error) {
	if r.publishBaseURL == "" {
		return Publication{}, nil
	}
	if !config.ValidRoomID(roomID) {
		return Publication{}, fmt.Errorf("无效 Room ID")
	}
	dir := filepath.Join(r.publishDirectory, roomID)
	if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
		return Publication{}, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return Publication{}, err
	}
	if !info.IsDir() {
		return Publication{}, fmt.Errorf("Room 发布路径不是目录")
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Publication{}, err
	}
	link, err := url.JoinPath(r.publishBaseURL, roomID)
	if err != nil {
		return Publication{}, err
	}
	return Publication{Directory: canonical, URL: strings.TrimRight(link, "/") + "/"}, nil
}
