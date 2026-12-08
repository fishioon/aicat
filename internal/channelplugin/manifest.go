package channelplugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/config"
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
	for _, field := range m.Fields {
		if field.Prepared {
			return true
		}
	}
	return false
}

type Capabilities struct {
	Send      bool              `json:"send"`
	SendImage bool              `json:"sendImage,omitempty"`
	GetMedia  *MediaPullOptions `json:"getMedia,omitempty"`
}

type MediaPullOptions struct {
	RoomContext bool `json:"roomContext,omitempty"`
	TimeoutMS   int  `json:"timeoutMs,omitempty"`
}

type Field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Prepared bool   `json:"prepared,omitempty"`
}

func inspectManifest(packageDir string, d Descriptor) (Manifest, string, error) {
	var pkg struct {
		Name    string    `json:"name"`
		Version string    `json:"version"`
		Aicat   *Manifest `json:"aicat"`
	}
	file := filepath.Join(packageDir, "package.json")
	info, err := os.Stat(file)
	if err != nil {
		return Manifest{}, "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return Manifest{}, "", errors.New("渠道包声明文件无效或过大")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return Manifest{}, "", err
	}
	if json.Unmarshal(raw, &pkg) != nil || pkg.Name != d.Package || pkg.Version != d.Version || pkg.Aicat == nil {
		return Manifest{}, "", errors.New("NPM 包缺少匹配的 aicat 渠道声明")
	}
	m := *pkg.Aicat
	if len(m.StatusMessages) > 8 {
		return Manifest{}, "", errors.New("渠道状态语言声明过多")
	}
	for language, messages := range m.StatusMessages {
		if language == "" || len(language) > 64 || len(messages) > 128 {
			return Manifest{}, "", errors.New("渠道状态语言声明无效")
		}
		for code, text := range messages {
			if code == "" || len(code) > 128 || strings.ContainsAny(code, "\x00\r\n") || strings.TrimSpace(text) == "" || len(text) > 1024 || strings.ContainsRune(text, 0) || !utf8.ValidString(code+text) {
				return Manifest{}, "", errors.New("渠道状态提示无效")
			}
		}
	}
	if m.API != ChannelAPI || m.ID != d.ID || m.Entry == "" || len(m.Fields) > 64 || len(m.IdentityFields) > 64 {
		return Manifest{}, "", errors.New("渠道 API 版本、标识或入口无效")
	}
	if options := m.Capabilities.GetMedia; options != nil && (options.TimeoutMS < 0 || options.TimeoutMS > 30_000) {
		return Manifest{}, "", errors.New("渠道取媒体超时声明无效")
	}
	if m.Capabilities.SendImage && !m.Capabilities.Send {
		return Manifest{}, "", errors.New("图片外发需要声明发送能力")
	}
	if m.Room != nil {
		if err = m.Room.Validate(); err != nil {
			return Manifest{}, "", err
		}
	}
	seen := map[string]bool{}
	for _, field := range m.Fields {
		if field.Key == "" || strings.ContainsAny(field.Key, ". /\\\x00\r\n") || len(field.Key) > 128 || len(field.Label) > 256 || seen[field.Key] || (field.Type != "string" && field.Type != "directory" && field.Type != "boolean" && field.Type != "secret") {
			return Manifest{}, "", errors.New("渠道配置字段无效")
		}
		seen[field.Key] = true
	}
	identitySeen := map[string]bool{}
	for _, key := range m.IdentityFields {
		if key == "" || identitySeen[key] {
			return Manifest{}, "", errors.New("渠道身份字段为空或重复")
		}
		identitySeen[key] = true
	}
	for _, key := range append(append([]string{}, m.IdentityFields...), m.SelfField) {
		if key == "" {
			continue
		}
		valid := false
		for _, field := range m.Fields {
			valid = valid || (field.Key == key && field.Required && (field.Type == "string" || field.Type == "directory"))
		}
		if !valid {
			return Manifest{}, "", errors.New("渠道身份字段必须是必填的公开文本字段")
		}
	}
	entry, err := safeEntry(packageDir, m.Entry)
	return m, entry, err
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
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("插件入口越界")
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("插件入口不可用")
	}
	return resolved, nil
}

func (s *Store) Manifest(id string) (Manifest, error) {
	d, ok := s.find(id)
	if !ok || d.Format != "aicat" {
		return Manifest{}, errors.New("不是 aicat 渠道包")
	}
	installed, err := s.Current(id)
	if err != nil {
		return Manifest{}, err
	}
	if _, err = s.installationEntry(id); err != nil {
		return Manifest{}, err
	}
	d.Version = installed.Version
	m, _, err := inspectManifest(filepath.Join(s.Directory(id), "node_modules", filepath.FromSlash(d.Package)), d)
	return m, err
}
