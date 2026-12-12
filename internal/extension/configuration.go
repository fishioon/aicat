package extension

import (
	"fmt"

	"github.com/fishioon/aicat/internal/config"
)

func (h *Host) ReadConfig(id string) (map[string]any, error) {
	it := h.find(id)
	if it == nil || it.parts.Messages == nil {
		return nil, fmt.Errorf("扩展没有配置：%s", id)
	}
	it.mu.Lock()
	defer it.mu.Unlock()
	return config.ReadExtension(h.home, id)
}
