package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/listenaddr"
	"gopkg.in/yaml.v3"
)

var updateMu sync.Mutex

func updateConfig(home string, edit func(*yaml.Node) error) error {
	updateMu.Lock()
	defer updateMu.Unlock()
	path := filepath.Join(home, "aicat.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("aicat.yaml must contain a mapping")
	}
	if err = edit(doc.Content[0]); err != nil {
		return err
	}
	if data, err = yaml.Marshal(&doc); err != nil {
		return err
	}
	return fileio.ReplaceSynced(path, data)
}

func updateSection(home, section string, edit func(*yaml.Node) error) error {
	return updateConfig(home, func(root *yaml.Node) error {
		n := mapping(value(root, section, yaml.MappingNode))
		if n == nil {
			return fmt.Errorf("%s must contain a mapping", section)
		}
		return edit(n)
	})
}

func SetMCPTargets(home string, targets any) error {
	return updateConfig(home, func(root *yaml.Node) error {
		mcp := mapping(value(root, "mcp", yaml.MappingNode))
		if mcp == nil {
			return errors.New("mcp must contain a mapping")
		}
		if err := value(mcp, "targets", yaml.SequenceNode).Encode(targets); err != nil {
			return err
		}
		// Retire the legacy extension in the same write as the first settings change.
		if extensions := field(root, "extensions"); extensions != nil && extensions.Kind == yaml.MappingNode {
			removeField(extensions, "mcp")
		}
		return nil
	})
}

func setSectionField(home, section, key string, kind yaml.Kind, val any) error {
	return updateSection(home, section, func(n *yaml.Node) error {
		return value(n, key, kind).Encode(val)
	})
}

func mapping(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "") {
		*n = yaml.Node{Kind: yaml.MappingNode}
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	return n
}

func field(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func removeField(m *yaml.Node, key string) {
	for i := 0; i < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func value(m *yaml.Node, key string, kind yaml.Kind) *yaml.Node {
	if n := field(m, key); n != nil {
		return n
	}
	n := &yaml.Node{Kind: kind}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, n)
	return n
}

func SetExtraPaths(home string, dirs []string) error {
	return updateConfig(home, func(root *yaml.Node) error {
		if len(dirs) == 0 {
			removeField(root, "extraPaths")
			return nil
		}
		return value(root, "extraPaths", yaml.SequenceNode).Encode(dirs)
	})
}

func SetCodexMirror(home string, enabled bool) error {
	return setSectionField(home, "messageExecution", "codexMirror", yaml.ScalarNode, enabled)
}

func SetRoomDefaultModel(home, agent, model string) error {
	return updateSection(home, "roomDefaults", func(n *yaml.Node) error {
		var defaults RoomDefaults
		if err := n.Decode(&defaults); err != nil {
			return err
		}
		if defaults.Settings().Agent != agent {
			return errors.New("Room Agent 已更改，请重新选择模型")
		}
		defaults.Model = model
		if err := defaults.Validate(); err != nil {
			return err
		}
		return value(n, "model", yaml.ScalarNode).Encode(model)
	})
}

func SetSystemProxyEnabled(home string, enabled bool) error {
	return setSectionField(home, "systemProxy", "enabled", yaml.ScalarNode, enabled)
}

func SetGatewayAddress(home, address string) error {
	if err := listenaddr.Validate(address); err != nil {
		return err
	}
	return setSectionField(home, "gateway", "addr", yaml.ScalarNode, address)
}

func SetPinnedDomains(home string, hosts []string) error {
	return setSectionField(home, "traffic", "pinnedDomains", yaml.SequenceNode, hosts)
}

func SetPreferences(home string, p Preferences) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return updateSection(home, "ui", func(n *yaml.Node) error {
		if err := value(n, "language", yaml.ScalarNode).Encode(p.Language); err != nil {
			return err
		}
		return value(n, "theme", yaml.ScalarNode).Encode(p.Theme)
	})
}

func SetInterceptEnabled(home, host string, enabled bool) error {
	host, err := InterceptHost(host)
	if err != nil {
		return err
	}
	return updateSection(home, "gateway", func(n *yaml.Node) error {
		list := value(n, "interceptHosts", yaml.SequenceNode)
		var hosts []string
		if err := list.Decode(&hosts); err != nil {
			return fmt.Errorf("interceptHosts: %w", err)
		}
		kept := []string{}
		for _, existing := range hosts {
			if Host(existing) != host {
				kept = append(kept, existing)
			}
		}
		if enabled {
			kept = append(kept, host)
		}
		return list.Encode(kept)
	})
}

func SetExtensionEnabled(home, id string, enabled bool) error {
	if id == "" {
		return fmt.Errorf("invalid extension id %q", id)
	}
	return updateSection(home, "extensions", func(exts *yaml.Node) error {
		section := mapping(value(exts, id, yaml.MappingNode))
		if section == nil {
			return fmt.Errorf("extensions.%s must contain a mapping", id)
		}
		return value(section, "enabled", yaml.ScalarNode).Encode(enabled)
	})
}

func (ch HTTPChannel) Normalized() (HTTPChannel, error) {
	ch.ID, ch.Name = strings.TrimSpace(ch.ID), strings.TrimSpace(ch.Name)
	if !ValidChannelID(ch.ID) {
		return HTTPChannel{}, fmt.Errorf("无效 HTTP 渠道 ID：%q", ch.ID)
	}
	return ch, nil
}

func SaveHTTPChannel(home string, ch HTTPChannel) error {
	ch, err := ch.Normalized()
	if err != nil {
		return err
	}
	return updateConfig(home, func(doc *yaml.Node) error {
		node := value(doc, "httpChannels", yaml.SequenceNode)
		var existing []HTTPChannel
		if node.Kind == yaml.SequenceNode {
			if err := node.Decode(&existing); err != nil {
				return err
			}
		}
		updated := false
		for i := range existing {
			if existing[i].ID == ch.ID {
				existing[i] = ch
				updated = true
				break
			}
		}
		if !updated {
			existing = append(existing, ch)
		}
		return node.Encode(existing)
	})
}

func RemoveHTTPChannel(home, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("HTTP 渠道 ID 不能为空")
	}
	return updateConfig(home, func(doc *yaml.Node) error {
		node := value(doc, "httpChannels", yaml.SequenceNode)
		var existing []HTTPChannel
		if node.Kind == yaml.SequenceNode {
			if err := node.Decode(&existing); err != nil {
				return err
			}
		}
		kept := make([]HTTPChannel, 0, len(existing))
		for _, ch := range existing {
			if ch.ID != id {
				kept = append(kept, ch)
			}
		}
		return node.Encode(kept)
	})
}

func ReadExtension(home, id string) (map[string]any, error) {
	cfg, err := Load(home)
	if err != nil {
		return nil, err
	}
	if values := cfg.Extensions[id].Values; values != nil {
		return values, nil
	}
	return map[string]any{}, nil
}

func UpdateExtension(home, id string, patch map[string]any) error {
	if id == "" {
		return errors.New("扩展 ID 不能为空")
	}
	if _, exists := patch["enabled"]; exists {
		return errors.New("请通过扩展开关修改启用状态")
	}
	return updateSection(home, "extensions", func(exts *yaml.Node) error {
		section := mapping(value(exts, id, yaml.MappingNode))
		if section == nil {
			return errors.New("扩展配置必须是映射")
		}
		if err := mergeExtension(section, patch); err != nil {
			return err
		}
		return section.Decode(&map[string]any{})
	})
}

func mergeExtension(section *yaml.Node, patch map[string]any) error {
	for key, next := range patch {
		node := value(section, key, yaml.MappingNode)
		if fields, ok := next.(map[string]any); ok {
			if node.Kind != yaml.MappingNode {
				*node = yaml.Node{Kind: yaml.MappingNode}
			}
			if err := mergeExtension(node, fields); err != nil {
				return err
			}
		} else if err := node.Encode(next); err != nil {
			return err
		}
	}
	return nil
}

func SetSchedule(home, key string, schedule *Schedule) error {
	return updateSection(home, "schedules", func(schedules *yaml.Node) error {
		if schedule != nil {
			return value(schedules, key, yaml.MappingNode).Encode(schedule)
		}
		removeField(schedules, key)
		return nil
	})
}
