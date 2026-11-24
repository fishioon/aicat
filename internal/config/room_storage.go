package config

import (
	"errors"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func InitializeRoomConfig(home string) error {
	path := filepath.Join(home, "aicat.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("aicat.yaml must contain a mapping")
	}
	root := doc.Content[0]
	hasLegacyRooms := mappingValue(root, "rooms") != nil
	defaultsNode := mappingValue(root, "roomDefaults")
	hasMode := defaultsNode != nil && mappingValue(defaultsNode, "mode") != nil
	if !hasLegacyRooms && !hasMode {
		return nil
	}
	return update(home, func(root *yaml.Node) error {
		current := mappingValue(root, "roomDefaults")
		rooms := mappingValue(root, "rooms")
		var mode *yaml.Node
		if current != nil {
			mode = mappingValue(current, "mode")
		}
		if rooms != nil || mode != nil {
			if err := archiveRoomConfig(home, rooms, mode); err != nil {
				return err
			}
		}
		removeMappingValue(root, "rooms")
		if current == nil || current.Kind != yaml.MappingNode || len(current.Content) == 0 {
			if !hasLegacyRooms {
				return nil
			}
			return value(root, "roomDefaults", yaml.MappingNode).Encode(DefaultRoomDefaults())
		}
		removeMappingValue(current, "mode")
		return nil
	})
}

func CreateRoomArchive(home string) (string, error) {
	root := filepath.Join(home, "room-archive")
	if err := os.Mkdir(root, 0700); err == nil {
		if err = syncRoomArchiveDir(home); err != nil {
			return "", err
		}
	} else if !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("Room 归档路径不是目录")
	}
	dir, err := os.MkdirTemp(root, "pre-v2-")
	if err != nil {
		return "", err
	}
	return dir, syncRoomArchiveDir(root)
}

func archiveRoomConfig(home string, rooms, mode *yaml.Node) error {
	legacy := map[string]any{}
	if rooms != nil {
		var value any
		if err := rooms.Decode(&value); err != nil {
			return err
		}
		legacy["rooms"] = value
	}
	if mode != nil {
		var value any
		if err := mode.Decode(&value); err != nil {
			return err
		}
		legacy["roomDefaults"] = map[string]any{"mode": value}
	}
	data, err := yaml.Marshal(legacy)
	if err != nil {
		return err
	}
	dir, err := CreateRoomArchive(home)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "room-config.yaml"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return syncRoomArchiveDir(dir)
}

func syncRoomArchiveDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func removeMappingValue(mapping *yaml.Node, key string) {
	if mapping.Kind != yaml.MappingNode {
		return
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			mapping.Content = append(mapping.Content[:index], mapping.Content[index+2:]...)
			return
		}
	}
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}
