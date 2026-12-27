package channelplugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
)

const ChannelAPI = 4

type Manifest struct {
	Agent          *AgentManifest               `json:"agent,omitempty"`
	ChannelID      string                       `json:"channel_id"`
	Scenes         map[string]string            `json:"scenes,omitempty"`
	StatusMessages map[string]map[string]string `json:"statusMessages,omitempty"`
	API            int                          `json:"api"`
	ID             string                       `json:"id"`
	Username       string                       `json:"username,omitempty"`
	Entry          string                       `json:"entry"`
	Room           *config.RoomTemplate         `json:"room,omitempty"`
	Fields         []Field                      `json:"fields"`
}

type Field struct {
	Section      string            `json:"section,omitempty"`
	DefaultValue string            `json:"defaultValue,omitempty"`
	Hint         map[string]string `json:"hint,omitempty"`
	Input        string            `json:"input,omitempty"`
	Placeholder  string            `json:"placeholder,omitempty"`
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Type         string            `json:"type"`
	Required     bool              `json:"required"`
}

type pluginFiles struct {
	dir, version, entry string
	manifest            Manifest
	agent               *AgentManifest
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
		return "", errors.New("插件包目录越界")
	}
	return resolvedPkg, nil
}

func inspect(dir string, d Descriptor) (pluginFiles, error) {
	packageDir, err := packageDirectory(dir, d.Package)
	if err != nil {
		return pluginFiles{}, err
	}
	if d.Format == AgentFormat {
		files, err := inspectAgent(packageDir, d)
		files.dir = dir
		return files, err
	}
	files := pluginFiles{dir: dir, version: d.Version}
	if d.Format == "aicat" {
		files.manifest, files.entry, err = inspectManifest(packageDir, d)
	} else {
		files.entry, err = inspectOpenClaw(packageDir, d)
	}
	return files, err
}

type npmPackage struct {
	Bin         json.RawMessage `json:"bin"`
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Aicat       *Manifest       `json:"aicat"`
}

func readPackage(packageDir string) (npmPackage, error) {
	var pkg npmPackage
	file, err := safeEntry(packageDir, "package.json")
	if err != nil {
		return pkg, err
	}
	if info, err := os.Stat(file); err != nil || info.Size() > 256<<10 {
		return pkg, errors.New("插件包声明文件无效或过大")
	}
	if kit.ReadJSON(file, &pkg) != nil {
		return pkg, errors.New("插件包声明文件无效")
	}
	return pkg, nil
}
func readManifest(packageDir string) (npmPackage, error) {
	pkg, err := readPackage(packageDir)
	if err != nil {
		return pkg, err
	}
	if pkg.Aicat == nil {
		return pkg, errors.New("安装包缺少 aicat 扩展声明")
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
	if m.Agent != nil || m.API != ChannelAPI {
		return Manifest{}, "", errors.New("渠道 API 版本不支持，请升级插件至 API 4")
	}
	if m.ID != d.ID || !config.ValidChannelID(m.ChannelID) || m.Entry == "" || len(m.Fields) > 64 {
		return Manifest{}, "", errors.New("渠道 API 版本、标识或入口无效")
	}
	for kind, scene := range m.Scenes {
		if (kind != "direct" && kind != "group") || len(scene) > 4096 || strings.ContainsRune(scene, 0) {
			return Manifest{}, "", errors.New("渠道场景描述无效")
		}
	}
	if m.Room != nil {
		if err := m.Room.Validate(); err != nil {
			return Manifest{}, "", err
		}
	}
	fields := make(map[string]Field, len(m.Fields))
	for _, f := range m.Fields {
		if f.Key == "password" && f.Type != "secret" || f.Key == "" || strings.ContainsAny(f.Key, ". /\\\x00\r\n") || len(f.Key) > 128 || len(f.Label) > 256 || fields[f.Key].Key != "" || !slices.Contains([]string{"string", "directory", "boolean", "secret"}, f.Type) {
			return Manifest{}, "", errors.New("渠道配置字段无效")
		}
		fields[f.Key] = f
	}
	if m.Username != "" {
		if !config.ValidUsername(m.Username) || fields["username"].Key != "" {
			return Manifest{}, "", errors.New("渠道固定 username 无效")
		}
	} else if uf, ok := fields["username"]; ok {
		if !uf.Required || uf.Type != "string" {
			return Manifest{}, "", errors.New("渠道 username 必须是必填文本字段")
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

func (m Manifest) NeedsUsername() bool {
	return slices.ContainsFunc(m.Fields, func(f Field) bool { return f.Key == "username" })
}

func (m Manifest) RequiresLogin() bool {
	for _, field := range m.Fields {
		if field.Required && (field.Key == "username" || field.Type == "secret") {
			return true
		}
	}
	return false
}
