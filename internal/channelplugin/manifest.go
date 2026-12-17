package channelplugin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
)

const ChannelAPI = 3

type Manifest struct {
	StatusMessages map[string]map[string]string `json:"statusMessages,omitempty"`
	IdentityFields []string                     `json:"identityFields"`
	SelfField      string                       `json:"selfField"`
	API            int                          `json:"api"`
	ID             string                       `json:"id"`
	Entry          string                       `json:"entry"`
	Capabilities   Capabilities                 `json:"capabilities"`
	Room           *config.RoomTemplate         `json:"room,omitempty"`
	Fields         []Field                      `json:"fields"`
}

func (m Manifest) HasOpenConfiguration() bool {
	return slices.ContainsFunc(m.Fields, func(f Field) bool { return f.Prepared })
}

type Capabilities struct {
	Send     bool              `json:"send"`
	SendFile bool              `json:"sendFile,omitempty"`
	GetMedia *MediaPullOptions `json:"getMedia,omitempty"`
}

type MediaPullOptions struct {
	RoomContext bool `json:"roomContext,omitempty"`
	TimeoutMS   int  `json:"timeoutMs,omitempty"`
}

type Field struct {
	Hint        map[string]string `json:"hint,omitempty"`
	Input       string            `json:"input,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Key         string            `json:"key"`
	Label       string            `json:"label"`
	Type        string            `json:"type"`
	Required    bool              `json:"required"`
	Prepared    bool              `json:"prepared,omitempty"`
}

type pluginFiles struct {
	dir, version, entry string
	manifest            Manifest
}

func withinDir(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func safeEntry(packageDir, entry string) (string, error) {
	if filepath.IsAbs(entry) {
		return "", errors.New("插件入口必须是包内相对路径")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(packageDir, entry))
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(packageDir)
	if err != nil {
		return "", err
	}
	if !withinDir(root, resolved) {
		return "", errors.New("插件入口越界")
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("插件入口不可用")
	}
	return resolved, nil
}

func packageDirectory(dir, name string) (string, error) {
	packageDir := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	resolvedPkg, err := filepath.EvalSymlinks(packageDir)
	if err != nil {
		return "", err
	}
	if !withinDir(root, resolvedPkg) {
		return "", errors.New("渠道包目录越界")
	}
	return resolvedPkg, nil
}

func inspect(dir string, d Descriptor) (pluginFiles, error) {
	packageDir, err := packageDirectory(dir, d.Package)
	if err != nil {
		return pluginFiles{}, err
	}
	files := pluginFiles{dir: dir, version: d.Version}
	if d.Format == "aicat" {
		files.manifest, files.entry, err = inspectManifest(packageDir, d)
	} else {
		files.entry, err = inspectOpenClaw(packageDir, d)
	}
	return files, err
}

type channelPackage struct {
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Description string    `json:"description"`
	Aicat       *Manifest `json:"aicat"`
}

func readManifest(packageDir string) (channelPackage, error) {
	var pkg channelPackage
	file, err := safeEntry(packageDir, "package.json")
	if err != nil {
		return pkg, err
	}
	if info, err := os.Stat(file); err != nil || info.Size() > 256<<10 {
		return pkg, errors.New("渠道包声明文件无效或过大")
	}
	if kit.ReadJSON(file, &pkg) != nil || pkg.Aicat == nil {
		return pkg, errors.New("安装包缺少匹配的 aicat 渠道声明")
	}
	return pkg, nil
}

func inspectManifest(packageDir string, d Descriptor) (Manifest, string, error) {
	pkg, err := readManifest(packageDir)
	if err != nil {
		return Manifest{}, "", err
	}
	if pkg.Name != d.Package || pkg.Version != d.Version {
		return Manifest{}, "", errors.New("NPM 包缺少匹配的 aicat 渠道声明")
	}
	m := *pkg.Aicat
	if len(m.StatusMessages) > 8 {
		return Manifest{}, "", errors.New("渠道状态语言声明过多")
	}
	for lang, msgs := range m.StatusMessages {
		if lang == "" || len(lang) > 64 || len(msgs) > 128 {
			return Manifest{}, "", errors.New("渠道状态语言声明无效")
		}
		for code, text := range msgs {
			if code == "" || len(code) > 128 || strings.ContainsAny(code, "\x00\r\n") || strings.TrimSpace(text) == "" || len(text) > 1024 || strings.ContainsRune(text, 0) || !utf8.ValidString(code+text) {
				return Manifest{}, "", errors.New("渠道状态提示无效")
			}
		}
	}
	if m.API != ChannelAPI || m.ID != d.ID || m.Entry == "" || len(m.Fields) > 64 || len(m.IdentityFields) > 64 {
		return Manifest{}, "", errors.New("渠道 API 版本、标识或入口无效")
	}
	if opt := m.Capabilities.GetMedia; opt != nil && (opt.TimeoutMS < 0 || opt.TimeoutMS > 30_000) {
		return Manifest{}, "", errors.New("渠道取媒体超时声明无效")
	}
	if m.Capabilities.SendFile && !m.Capabilities.Send {
		return Manifest{}, "", errors.New("文件外发需要声明发送能力")
	}
	if m.Room != nil {
		if err := m.Room.Validate(); err != nil {
			return Manifest{}, "", err
		}
	}
	fields := make(map[string]Field, len(m.Fields))
	for _, f := range m.Fields {
		if f.Key == "" || strings.ContainsAny(f.Key, ". /\\\x00\r\n") || len(f.Key) > 128 || len(f.Label) > 256 || fields[f.Key].Key != "" || !slices.Contains([]string{"string", "directory", "boolean", "secret"}, f.Type) {
			return Manifest{}, "", errors.New("渠道配置字段无效")
		}
		fields[f.Key] = f
	}
	idSeen := map[string]bool{}
	for _, key := range m.IdentityFields {
		if key == "" || idSeen[key] {
			return Manifest{}, "", errors.New("渠道身份字段为空或重复")
		}
		idSeen[key] = true
	}
	for _, key := range append(slices.Clone(m.IdentityFields), m.SelfField) {
		if key != "" && (!fields[key].Required || (fields[key].Type != "string" && fields[key].Type != "directory")) {
			return Manifest{}, "", errors.New("渠道身份字段必须是必填的公开文本字段")
		}
	}
	entry, err := safeEntry(packageDir, m.Entry)
	return m, entry, err
}

func inspectOpenClaw(packageDir string, d Descriptor) (string, error) {
	var manifest struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		OpenClaw struct {
			Extensions []string `json:"extensions"`
		} `json:"openclaw"`
	}
	if err := kit.ReadJSON(filepath.Join(packageDir, "package.json"), &manifest); err != nil {
		return "", err
	}
	if manifest.Name != d.Package || manifest.Version != d.Version || len(manifest.OpenClaw.Extensions) != 1 {
		return "", errors.New("渠道插件声明与安装目录不一致")
	}
	var plugin struct {
		ID       string   `json:"id"`
		Channels []string `json:"channels"`
	}
	if kit.ReadJSON(filepath.Join(packageDir, "openclaw.plugin.json"), &plugin) != nil || plugin.ID == "" {
		return "", errors.New("渠道插件 manifest 无效")
	}
	if !slices.Contains(plugin.Channels, d.ID) {
		return "", errors.New("渠道插件未声明目标渠道")
	}
	return safeEntry(packageDir, manifest.OpenClaw.Extensions[0])
}
