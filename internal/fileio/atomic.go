package fileio

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// WriteAtomic replaces a file in an existing directory. SyncDir follows the
// platform's durability rules after the rename.
func WriteAtomic(path string, data []byte) error {
	if err := ReplaceSynced(path, data); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// ReplaceSynced flushes the file before rename. Callers treat rename as the commit point.
func ReplaceSynced(path string, data []byte) error {
	return replace(path, data, true)
}

// ReplaceCache atomically publishes data that can be downloaded again.
func ReplaceCache(path string, data []byte) error {
	return replace(path, data, false)
}

func replace(path string, data []byte, syncFile bool) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil && syncFile {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func WriteJSONAtomic(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(data, '\n'))
}
