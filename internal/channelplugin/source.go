package channelplugin

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fishioon/aicat/internal/kit"
)

const SourceOperationID = ":source"

// Only direct registry specs qualify. A tarball, git checkout or npm alias
// can declare any package name, so never infer trust from its manifest.
var officialSpec = regexp.MustCompile(`^(@aicat/[a-z0-9][a-z0-9._-]*)(?:@(?:[a-zA-Z][a-zA-Z0-9._-]*|[~^]?[0-9]+(?:\.[0-9]+){0,2}(?:-[a-zA-Z0-9.-]+)?(?:\+[a-zA-Z0-9.-]+)?))?$`)

func (d Descriptor) trustedDependency() string {
	if d.Registry != registry() {
		return ""
	}
	spec := d.Source
	if spec == "" {
		spec = d.npmTarget()
	}
	m := officialSpec.FindStringSubmatch(spec)
	if m == nil || (d.Package != "" && d.Package != m[1]) {
		return ""
	}
	return m[1]
}

type SourceRequest struct {
	Source     string `json:"source"`
	ACPPackage string `json:"acpPackage,omitempty"`
}

func DisplaySource(spec string) string {
	clean, _, _ := strings.Cut(spec, "?")
	return clean
}

func validateSpec(spec string) error {
	if spec == "" || len(spec) > 8192 || strings.HasPrefix(spec, "-") || strings.ContainsAny(spec, "\x00\r\n") {
		return errors.New("请输入有效的安装来源")
	}
	if strings.Contains(spec, "://") {
		u, err := url.Parse(spec)
		if err != nil || (u.User != nil && !(u.Scheme == "git+ssh" && u.User.String() == "git")) {
			return errors.New("安装来源不能包含账号密码或令牌")
		}
	}
	return nil
}

// Bun fetches GitHub web URLs anonymously. Its Git transport can also use the system credential helper.
var githubRepo = regexp.MustCompile(`^(?:(?:git\+)?https://github\.com/|github:)?([\w.-]+/[\w.-]+)/?(#[^?]*)?$`)

func (s *Store) InstallSource(ctx context.Context, request SourceRequest, guard func(Descriptor) error) (Descriptor, error) {
	var d Descriptor
	err := s.operate(ctx, SourceOperationID, "install", func(ctx context.Context) error {
		var err error
		spec := strings.TrimSpace(request.Source)
		if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
			if spec, err = filepath.Abs(spec); err != nil {
				return err
			}
		}
		if err = validateSpec(spec); err != nil {
			return err
		}
		d = Descriptor{Source: spec, Registry: registry()}
		if strings.HasPrefix(spec, acpPrefix) {
			if request.ACPPackage == "" {
				return errors.New("请从 ACP Registry 选择要安装并检测的包")
			}
			if _, ok := s.Descriptor("acp-" + strings.TrimPrefix(spec, acpPrefix)); ok {
				return errors.New("此 Agent 已登记，请在扩展详情中检查更新")
			}
			d, err = resolveACP(ctx, spec, request.ACPPackage, nil)
			if err != nil {
				return err
			}
		}
		d, err = s.prepare(ctx, d, nil, guard)
		if err == nil {
			s.operations.mu.Lock()
			delete(s.operations.values, d.ID)
			s.operations.mu.Unlock()
		}
		return err
	})
	return d, err
}

func sourceDescriptor(stage, spec, registry string) (Descriptor, error) {
	var project struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := kit.ReadJSON(filepath.Join(stage, "package.json"), &project); err != nil || len(project.Dependencies) != 1 {
		return Descriptor{}, errors.New("请一次安装一个插件")
	}
	var name string
	for name = range project.Dependencies {
	}
	if !validPackage(name) {
		return Descriptor{}, errors.New("NPM 包名无效")
	}
	dir, err := packageDirectory(stage, name)
	if err != nil {
		return Descriptor{}, err
	}
	pkg, err := readManifest(dir)
	if err != nil {
		return Descriptor{}, err
	}
	if pkg.Name != name || len(pkg.Description) > 1024 {
		return Descriptor{}, errors.New("安装包身份或简介无效")
	}
	d := Descriptor{Format: "aicat", ID: pkg.Aicat.ID, Name: name, Summary: pkg.Description, Package: name, Version: pkg.Version, Registry: registry, Source: spec}
	if pkg.Aicat.Agent != nil {
		d.Format = AgentFormat
		if pkg.Aicat.Name != "" {
			d.Name = pkg.Aicat.Name
		}
	}
	if strings.HasPrefix(name, "@") {
		d.Publisher, _, _ = strings.Cut(name[1:], "/")
	}
	return d, validateDescriptor(d)
}
