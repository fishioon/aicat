package channelplugin

import (
	"cmp"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
)

type Descriptor struct {
	ACP       *ACPLaunch `json:"acp,omitempty"`
	Source    string     `json:"source,omitempty"`
	Reference string     `json:"reference,omitempty"`
	Format    string     `json:"format,omitempty"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Summary   string     `json:"summary"`
	Package   string     `json:"package"`
	Version   string     `json:"version"`
	Publisher string     `json:"publisher"`
	Registry  string     `json:"registry"`
}

func NPMRegistryURL(name string) string {
	if name == config.NPMMirror {
		return mirrorRegistry()
	}
	return registry()
}

// Keep package identity and script permissions independent of the download endpoint.
func (d Descriptor) DownloadRegistry(name string) string {
	if d.Registry != registry() {
		return d.Registry
	}
	return NPMRegistryURL(name)
}

var Catalog = builtinCatalog()

func builtinCatalog() []Descriptor {
	var all []Descriptor
	for _, a := range agentcatalog.Packages() {
		all = append(all, Descriptor{ID: a.ID, Name: a.Name, Summary: a.Summary, Format: AgentFormat, Version: a.Version, Package: a.NPM, Publisher: a.Publisher, Registry: registry()})
	}
	return append(all,
		Descriptor{ID: "wecom-local", Name: "企业微信", Summary: "读取客户端会话消息到 Room，经授权可通过客户端发送文本", Format: "aicat", Package: "@aicat/wecom-local", Source: "https://github.com/fishioon/aicat-wecom-local", Publisher: "aicat", Registry: registry()},
		Descriptor{ID: "xchat", Name: "XChat", Summary: "接收 X 的一对一加密私信，经授权回复文字消息", Format: "aicat", Package: "@aicat/xchat", Source: "https://github.com/fishioon/aicat-xchat", Publisher: "aicat", Registry: registry()})
}

var (
	catalogMu    sync.Mutex
	fixedVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

func validVersion(v string) bool { return len(v) <= 128 && fixedVersion.MatchString(v) }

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
	for i, d := range added {
		if d.Reference != "" {
			sep := "@"
			if strings.HasPrefix(d.Source, "https://github.com/") {
				sep = "#"
			}
			d.Source += sep + d.Reference
			d.Reference = ""
			added[i] = d
		}
		if err := validateDescriptor(d); err != nil {
			return nil, nil, err
		}
		if seen[d.ID] {
			return nil, nil, errors.New("渠道包标识重复")
		}
		seen[d.ID] = true
		if d.ACP != nil {
			d.Name = cmp.Or(acpDisplayNames[d.Package], d.Name)
		}
		merged := false
		for i, b := range Catalog {
			if b.ID == d.ID {
				if d.Source == "" || d.Package != b.Package || d.Format != b.Format {
					return nil, nil, errors.New("不能改变推荐渠道的包身份或格式")
				}
				if d.Source != b.Source {
					d.Name, d.Summary, d.Publisher = b.Name, b.Summary, b.Publisher
					result[i] = d
				}
				merged = true
			}
		}
		if !merged {
			result = append(result, d)
		}
	}
	return result, added, nil
}

func validPackage(name string) bool {
	parts := strings.Split(strings.TrimPrefix(name, "@"), "/")
	return !strings.HasPrefix(name, "-") && len(name) <= 214 && len(parts) <= 2 && (len(parts) == 2) == strings.HasPrefix(name, "@") && !slices.ContainsFunc(parts, func(p string) bool { return !config.ValidChannelID(p) })
}

func validateDescriptor(d Descriptor) error {
	if len(d.ID) > 128 || !config.ValidChannelID(d.ID) || !validVersion(d.Version) || (d.Format != "aicat" && d.Format != "openclaw" && d.Format != AgentFormat) {
		return errors.New("渠道包标识、版本或格式无效")
	}
	if d.ACP != nil && (d.Format != AgentFormat || !strings.HasPrefix(d.Source, acpPrefix) || d.ID != "acp-"+strings.TrimPrefix(d.Source, acpPrefix) || !validLaunch(d.ACP) || d.Registry != registry() || !acpPackage.MatchString(d.Package)) {
		return errors.New("ACP 安装记录无效")
	}
	if _, reserved := agentcatalog.Lookup(d.ID); reserved {
		return errors.New("此 Agent 仅支持官方安装包")
	}
	if !validPackage(d.Package) {
		return errors.New("NPM 包名无效")
	}
	if d.Source != "" {
		if err := validateSpec(d.Source); err != nil {
			return err
		}
	}
	u, err := url.Parse(d.Registry)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
		return errors.New("NPM registry 必须使用 HTTPS，本机测试服务除外")
	}
	return nil
}

func (s *Store) removeSource(added []Descriptor, id string) error {
	i := slices.IndexFunc(added, func(d Descriptor) bool { return d.ID == id && d.Source != "" })
	if i < 0 {
		return nil
	}
	return fileio.WriteJSONAtomic(filepath.Join(s.home, "channel-catalog.json"), slices.Delete(added, i, i+1))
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
			if d.Source == b.Source {
				return s.removeSource(added, d.ID)
			}
		}
	}
	found := false
	for i, cur := range added {
		if cur.ID == d.ID {
			if (cur.ACP == nil) != (d.ACP == nil) || cur.Package != d.Package || cur.Format != d.Format || (!source && (cur.Registry != d.Registry || cur.Source != d.Source)) {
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
