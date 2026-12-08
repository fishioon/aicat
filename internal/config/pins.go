package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// SetPinnedDomains persists sidebar shortcuts without changing capture limits.
func SetPinnedDomains(home string, hosts []string) error {
	return update(home, func(root *yaml.Node) error {
		n := value(root, "traffic", yaml.MappingNode)
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("traffic must contain a mapping")
		}
		return value(n, "pinnedDomains", yaml.SequenceNode).Encode(hosts)
	})
}
