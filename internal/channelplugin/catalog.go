package channelplugin

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
)

type Descriptor struct {
	Source    string `json:"source,omitempty"`
	Reference string `json:"reference,omitempty"`
	Format    string `json:"format,omitempty"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Package   string `json:"package"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	Registry  string `json:"registry"`
}

var Catalog = []Descriptor{
	{ID: "wecom", Name: "企业微信 BOT", Summary: "官方 OpenClaw 企业微信长连接机器人插件", Package: "@wecom/wecom-openclaw-plugin", Version: catalogVersion("2026.10.30"), Publisher: "WecomTeam", Registry: registry()},
	{ID: "wecom-local", Name: "企业微信客户端", Summary: "读取客户端会话消息到 Room，经授权可通过客户端发送文本", Format: "aicat", Package: "@aicat/wecom-local", Version: "0.1.14", Publisher: "aicat", Registry: registry()},
	{ID: "wechat-linux", Name: "Linux 微信", Summary: "经 Webox 读取备注以 webox. 开头的微信会话到 Room，经授权回复文本", Format: "aicat", Package: "@aicat/wechat-linux", Version: "0.1.3", Publisher: "aicat", Registry: registry()},
}

var (
	catalogMu    sync.Mutex
	fixedVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

func validVersion(v string) bool { return len(v) <= 128 && fixedVersion.MatchString(v) }
func validSlug(s string) bool {
	return s != "" && s != "." && s != ".." && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789._-") == ""
}

func (s *Store) Descriptors() ([]Descriptor, error) { all, _, err := s.readCatalog(); return all, err }

func (s *Store) Descriptor(id string) (Descriptor, bool) {
	all, err := s.Descriptors()
	if err == nil {
		for _, d := range all {
			if d.ID == id {
				return d, true
			}
		}
	}
	return Descriptor{}, false
}

func (s *Store) readCatalog() ([]Descriptor, []Descriptor, error) {
	result := slices.Clone(Catalog)
	var added []Descriptor
	if err := kit.ReadJSON(filepath.Join(s.home, "channel-catalog.json"), &added); err != nil {
		if os.IsNotExist(err) {
			return result, nil, nil
		}
		var pe *os.PathError
		if errors.As(err, &pe) {
			return nil, nil, err
		}
		return nil, nil, errors.New("已登记渠道包目录损坏")
	}
	seen := map[string]bool{}
	for _, d := range added {
		if err := validateDescriptor(d); err != nil {
			return nil, nil, err
		}
		if seen[d.ID] {
			return nil, nil, errors.New("渠道包标识重复")
		}
		seen[d.ID] = true
		merged := false
		for i, b := range Catalog {
			if b.ID == d.ID {
				if d.Source == "" || d.Package != b.Package || d.Format != b.Format {
					return nil, nil, errors.New("不能改变推荐渠道的包身份或格式")
				}
				result[i], merged = d, true
			}
		}
		if !merged {
			result = append(result, d)
		}
	}
	return result, added, nil
}

func validateDescriptor(d Descriptor) error {
	if len(d.ID) > 128 || !validSlug(d.ID) || !validVersion(d.Version) || (d.Format != "aicat" && d.Format != "openclaw") {
		return errors.New("渠道包标识、版本或格式无效")
	}
	parts := strings.Split(strings.TrimPrefix(d.Package, "@"), "/")
	if d.Package == "" || len(d.Package) > 214 || len(parts) > 2 || (len(parts) == 2) != strings.HasPrefix(d.Package, "@") || slices.ContainsFunc(parts, func(p string) bool { return !validSlug(p) }) {
		return errors.New("NPM 包名无效")
	}
	if d.Source != "" {
		if _, err := ParseSource(d.Source, d.Reference); err != nil {
			return err
		}
	}
	u, err := url.Parse(d.Registry)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
		return errors.New("NPM registry 必须使用 HTTPS，本机测试服务除外")
	}
	return nil
}

func (s *Store) register(d Descriptor, source bool) error {
	if err := validateDescriptor(d); err != nil {
		return err
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	_, added, err := s.readCatalog()
	if err != nil {
		return err
	}
	for _, b := range Catalog {
		if b.ID == d.ID {
			if !source || b.Package != d.Package || b.Format != d.Format {
				return errors.New("不能覆盖推荐渠道的包身份或格式")
			}
			d.Name, d.Summary, d.Publisher = b.Name, b.Summary, b.Publisher
		}
	}
	found := false
	for i, cur := range added {
		if cur.ID == d.ID {
			if cur.Package != d.Package || cur.Format != d.Format || (!source && (cur.Registry != d.Registry || cur.Source != d.Source)) {
				return errors.New("不能改变已登记渠道的包身份、格式或来源")
			}
			added[i], found = d, true
		}
	}
	if !found {
		added = append(added, d)
	}
	if err = os.MkdirAll(s.home, 0700); err != nil {
		return err
	}
	return fileio.WriteJSONAtomic(filepath.Join(s.home, "channel-catalog.json"), added)
}
