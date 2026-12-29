package config

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/listenaddr"
	"go.yaml.in/yaml/v4"
)

var updateMu sync.Mutex

func updateConfig(home string, edit func(*yaml.Node) error) error {
	updateMu.Lock()
	defer updateMu.Unlock()
	path := layout.Config(home)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Load(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("aicat.yaml must contain a mapping")
	}
	if err = edit(doc.Content[0]); err != nil {
		return err
	}
	if data, err = yaml.Dump(&doc); err != nil {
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

func SetProviders(home string, providers []Provider) error {
	return updateConfig(home, func(root *yaml.Node) error {
		return value(root, "providers", yaml.SequenceNode).Encode(providers)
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

func SetDefaultAgent(home, id string) error {
	if !ValidChannelID(id) {
		return errors.New("无效的 Agent 标识")
	}
	return setSectionField(home, "roomDefaults", "agent", yaml.ScalarNode, id)
}

// A concurrent manual selection always wins over initial discovery.
func SetInitialAgent(home, id string) error {
	if !ValidChannelID(id) {
		return errors.New("无效的 Agent 标识")
	}
	return updateSection(home, "roomDefaults", func(n *yaml.Node) error {
		if current := field(n, "agent"); current != nil && current.Value != "" {
			return nil
		}
		return value(n, "agent", yaml.ScalarNode).Encode(id)
	})
}

func editAgent(home, id string, update func(*yaml.Node) error) error {
	if !ValidChannelID(id) {
		return errors.New("无效的 Agent 标识")
	}
	return updateSection(home, "extensions", func(exts *yaml.Node) error {
		section := mapping(value(exts, id, yaml.MappingNode))
		if section == nil {
			return fmt.Errorf("extensions.%s must contain a mapping", id)
		}
		if err := update(section); err != nil {
			return err
		}
		if len(section.Content) == 0 {
			removeField(exts, id)
		}
		return nil
	})
}

// A new login or source must never inherit a previous user's Room thread.
// Swap the two model preferences in the same write as the source.
func ChangeACPProfile(home, id string, gateway *bool) error {
	return editAgent(home, id, func(section *yaml.Node) error {
		if gateway != nil {
			current, other := field(section, "defaultModel"), field(section, "acpAlternateModel")
			var a, b string
			if current != nil {
				a = current.Value
			}
			if other != nil {
				b = other.Value
			}
			for k, v := range map[string]string{"defaultModel": b, "acpAlternateModel": a} {
				if v == "" {
					removeField(section, k)
				} else if err := value(section, k, yaml.ScalarNode).Encode(v); err != nil {
					return err
				}
			}
			if err := value(section, "acpGateway", yaml.ScalarNode).Encode(*gateway); err != nil {
				return err
			}
		}
		return value(section, "acpRevision", yaml.ScalarNode).Encode(rand.Text())
	})
}

func SetAgentAccount(home, id, session string) error {
	return editAgent(home, id, func(section *yaml.Node) error {
		if session == "" {
			removeField(section, "accountSession")
			return nil
		}
		return value(section, "accountSession", yaml.ScalarNode).Encode(session)
	})
}

// Initialize only once, even if catalogs change concurrently with a manual choice.
func SetAgentModel(home, id, model string, initial bool) error {
	if model == "" {
		return errors.New("请选择可用模型")
	}
	if err := (RoomSettings{Model: model}).Validate(); err != nil {
		return err
	}
	return editAgent(home, id, func(section *yaml.Node) error {
		if current := field(section, "defaultModel"); initial && current != nil && current.Value != "" {
			return nil
		}
		return value(section, "defaultModel", yaml.ScalarNode).Encode(model)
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

func SetNPMRegistry(home, name string) error {
	if err := validateNPMRegistry(name); err != nil {
		return err
	}
	return updateConfig(home, func(root *yaml.Node) error {
		return value(root, "npmRegistry", yaml.ScalarNode).Encode(name)
	})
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

func SaveChannel(home string, ch Channel, settings map[string]any) error {
	if !ch.Valid() {
		return errors.New("无效渠道账号配置")
	}
	return updateSection(home, "extensions", func(exts *yaml.Node) error {
		entry := Extension{Channel: &ch}
		if current := field(exts, ch.ExtensionID()); current == nil || field(current, "channel") == nil {
			// Groups already default to off. Only new accounts opt out of the legacy direct-chat default.
			entry.TriggerDefaults = map[string]RoomOverrides{"direct": {Automatic: new(false)}}
		} else if rules := field(current, "triggerDefaults"); rules != nil {
			if err := rules.Decode(&entry.TriggerDefaults); err != nil {
				return err
			}
		}
		if len(settings) > 0 {
			entry.Values = map[string]any{"settings": settings}
		}
		return value(exts, ch.ExtensionID(), yaml.MappingNode).Encode(entry)
	})
}

func SetAccountRules(home, id, kind string, rules RoomOverrides) error {
	if kind != "direct" && kind != "group" {
		return errors.New("无效的会话类型")
	}
	return updateSection(home, "extensions", func(exts *yaml.Node) error {
		section := field(exts, id)
		if section == nil || field(section, "channel") == nil {
			return errors.New("渠道账号不存在")
		}
		defaults := value(section, "triggerDefaults", yaml.MappingNode)
		if rules == (RoomOverrides{}) {
			removeField(defaults, kind)
			if len(defaults.Content) == 0 {
				removeField(section, "triggerDefaults")
			}
			return nil
		}
		return value(defaults, kind, yaml.MappingNode).Encode(rules)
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
