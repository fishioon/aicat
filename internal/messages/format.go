package messages

import (
	"bytes"
	_ "embed"
	"os"

	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
)

//go:embed format.md
var messageFormat []byte

func EnsureMessageFormat(home string) error {
	if err := os.MkdirAll(layout.Cache(home), 0700); err != nil {
		return err
	}
	path := layout.MessageFormat(home)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(messageFormat)) {
		if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, messageFormat) {
			return nil
		}
	}
	return fileio.ReplaceCache(path, messageFormat)
}
