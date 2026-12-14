package locales

import (
	"embed"
	"encoding/json"
	"sync"

	"github.com/egoist/mygo/i18n"
	_ "github.com/egoist/mygo/locales/zh-Hans"
)

//go:embed *.json
var files embed.FS

var (
	catalog   *i18n.Catalog
	indexOnce sync.Once
	bySource  map[string]string
)

func init() {
	var err error
	if catalog, err = i18n.NewCatalog(files, "zh-Hans"); err != nil {
		panic(err)
	}
	i18n.Register(catalog)
}

func Text(source string) string {
	indexOnce.Do(func() {
		data, err := files.ReadFile("zh-Hans.json")
		if err != nil {
			panic(err)
		}
		var messages map[string]string
		if err := json.Unmarshal(data, &messages); err != nil {
			panic(err)
		}
		bySource = make(map[string]string, len(messages))
		for key, value := range messages {
			if key != "@@locale" {
				bySource[value] = key
			}
		}
	})
	if key, ok := bySource[source]; ok {
		return catalog.Format(i18n.Locale(), key, nil)
	}
	return source
}
