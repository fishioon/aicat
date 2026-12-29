package systemproxy

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/fileio"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/listenaddr"
)

type service struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Proxies  map[string]any `json:"proxies"`
	Disabled bool           `json:"disabled,omitempty"`
	Unlisted bool           `json:"unlisted,omitempty"`
}

type change struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Before   map[string]any `json:"before"`
	After    map[string]any `json:"after"`
	Progress *writeProgress `json:"progress,omitempty"`
}

type writeProgress struct {
	Current map[string]any `json:"current"`
	Pending map[string]any `json:"pending,omitempty"`
}

type snapshot struct {
	Version  int      `json:"version"`
	OwnerPID int      `json:"ownerPid"`
	Changes  []change `json:"changes"`
}

type Status struct {
	Supported      bool     `json:"supported"`
	Enabled        bool     `json:"enabled"`
	Recovery       bool     `json:"recovery"`
	Services       []string `json:"services"`
	Problem        string   `json:"problem,omitempty"`
	OwnedElsewhere bool     `json:"ownedElsewhere,omitempty"`
}

type Manager struct {
	mu   sync.Mutex
	path string
}

var (
	ErrOwnedElsewhere = errors.New("系统代理由另一个正在运行的 aicat 进程管理")
	extraEnableKeys   = []string{"ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable", "SOCKSEnable"}
	allEnableKeys     = []string{"HTTPEnable", "HTTPSEnable", "SOCKSEnable", "ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable"}
)

func New(home string) *Manager {
	return &Manager{path: filepath.Join(layout.State(home), "system-proxy.json")}
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := Status{Supported: supported, Services: []string{}}
	saved, err := m.load()
	if errors.Is(err, os.ErrNotExist) {
		return status
	}
	status.Recovery = true
	if err != nil {
		status.Problem = err.Error()
		return status
	}
	if saved.OwnerPID != 0 && saved.OwnerPID != os.Getpid() && ownerAlive(saved.OwnerPID) {
		status.OwnedElsewhere, status.Problem = true, ErrOwnedElsewhere.Error()
		return status
	}
	current, err := readServices()
	if err != nil {
		status.Problem = err.Error()
		return status
	}
	byID := index(current)
	interrupted := false
	for _, c := range saved.Changes {
		if now, ok := byID[c.ID]; ok {
			if !now.Disabled && !now.Unlisted && equal(now.Proxies, c.After) {
				status.Services = append(status.Services, c.Name)
			} else if c.Progress != nil && ownedState(now.Proxies, c) && !equal(now.Proxies, c.Before) {
				interrupted = true
			}
		}
	}
	status.Enabled = len(status.Services) > 0
	if len(status.Services) != len(saved.Changes) {
		status.Problem = "部分网络设置与 aicat 接管时不一致；恢复时会保留这些修改。"
		if interrupted {
			status.Problem = "系统代理操作未完成，已保留逐命令恢复记录，请恢复原设置。"
		}
	}
	status.Recovery = saved.OwnerPID != os.Getpid() || status.Problem != ""
	return status
}

func (m *Manager) Enable(addr string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !supported {
		return errors.New("当前平台不支持系统代理")
	}
	if _, err := m.load(); err == nil {
		return errors.New("已有代理恢复记录，请先恢复原设置")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	host, rawPort, err := net.SplitHostPort(addr)
	ip, _, parseErr := listenaddr.Parse(addr)
	if err != nil || parseErr != nil || !listenaddr.IsLocal(ip) {
		return errors.New("系统代理只能指向本机网关地址")
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("无效的网关端口")
	}
	services, err := readServices()
	if err != nil {
		return err
	}
	saved := snapshot{Version: 1, OwnerPID: os.Getpid()}
	for _, s := range services {
		if s.Disabled || s.Unlisted {
			continue
		}
		before := s.Proxies
		if before == nil {
			before = map[string]any{}
		}
		after := clone(before)
		for _, key := range extraEnableKeys {
			after[key] = float64(0)
		}
		for _, prefix := range []string{"HTTP", "HTTPS"} {
			after[prefix+"Enable"], after[prefix+"Proxy"], after[prefix+"Port"] = float64(1), host, float64(port)
			delete(after, prefix+"User")
			delete(after, prefix+"Password")
		}
		if !equal(before, after) {
			saved.Changes = append(saved.Changes, change{ID: s.ID, Name: s.Name, Before: before, After: after})
		}
	}
	if len(saved.Changes) == 0 {
		return errors.New("没有可接管的网络服务，或代理已由其它实例指向 aicat")
	}
	if err := validateChanges(saved.Changes); err != nil {
		return err
	}
	for _, c := range saved.Changes {
		if _, err := proxyCommands(change{Name: c.Name, Before: c.After, After: c.Before}); err != nil {
			return fmt.Errorf("%s 原设置无法安全恢复: %w", c.Name, err)
		}
	}
	if err := m.save(saved); err != nil {
		return err
	}
	if err := m.applyLocked(&saved, saved.Changes); err != nil {
		return errors.Join(err, m.restoreLocked())
	}
	return nil
}

func (m *Manager) Restore() error { m.mu.Lock(); defer m.mu.Unlock(); return m.restoreLocked() }

func (m *Manager) restoreLocked() error {
	saved, err := m.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if saved.OwnerPID != 0 && saved.OwnerPID != os.Getpid() && ownerAlive(saved.OwnerPID) {
		return ErrOwnedElsewhere
	}
	current, err := readServices()
	if err != nil {
		return err
	}
	byID := index(current)
	var undo []change
	var conflicts []string
	for _, c := range saved.Changes {
		now, ok := byID[c.ID]
		if !ok {
			continue
		}
		switch {
		case equal(now.Proxies, c.Before):
		case ownedState(now.Proxies, c):
			undo = append(undo, change{ID: c.ID, Name: c.Name, Before: now.Proxies, After: c.Before})
		default:
			conflicts = append(conflicts, c.Name)
		}
	}
	if len(undo) > 0 {
		if err := m.applyLocked(&saved, undo); err != nil {
			return err
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("以下网络服务的代理设置已变更，保留现状与恢复记录：%s", strings.Join(conflicts, "、"))
	}
	if err := os.Remove(m.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func ownedState(current map[string]any, c change) bool {
	if c.Progress == nil {
		return equal(current, c.After)
	}
	return equal(current, c.Progress.Current) || c.Progress.Pending != nil && equal(current, c.Progress.Pending)
}

func (m *Manager) applyLocked(saved *snapshot, changes []change) error {
	return applyChanges(changes, func(id string, progress *writeProgress) error {
		if i := slices.IndexFunc(saved.Changes, func(c change) bool { return c.ID == id }); i >= 0 {
			saved.Changes[i].Progress = progress
			return m.save(*saved)
		}
		return errors.New("代理进度没有对应的恢复记录")
	})
}

func (m *Manager) load() (snapshot, error) {
	var s snapshot
	info, err := os.Lstat(m.path)
	if err != nil {
		return s, err
	}
	if !info.Mode().IsRegular() {
		return s, errors.New("代理恢复记录必须是普通文件")
	}
	if err = kit.ReadJSON(m.path, &s); err != nil {
		return s, fmt.Errorf("读取代理恢复记录：%w", err)
	}
	if s.Version != 1 || len(s.Changes) == 0 {
		return s, errors.New("代理恢复记录无效")
	}
	return s, nil
}

func (m *Manager) save(s snapshot) error {
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("代理恢复目录不能是符号链接")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(m.path, b)
}

func clone(value map[string]any) map[string]any {
	b, _ := json.Marshal(value)
	var result map[string]any
	_ = json.Unmarshal(b, &result)
	return result
}

func equal(a, b map[string]any) bool {
	a, b = clone(a), clone(b)
	for _, d := range []map[string]any{a, b} {
		for _, key := range allEnableKeys {
			switch d[key] {
			case false, float64(0):
				delete(d, key)
			case true:
				d[key] = float64(1)
			}
		}
		for _, prefix := range []string{"HTTP", "HTTPS"} {
			if d[prefix+"Enable"] == nil {
				if d[prefix+"Proxy"] == "" {
					delete(d, prefix+"Proxy")
				}
				if d[prefix+"Port"] == float64(0) {
					delete(d, prefix+"Port")
				}
			}
		}
	}
	return (len(a) == 0 && len(b) == 0) || reflect.DeepEqual(a, b)
}

func index(services []service) map[string]service {
	result := make(map[string]service, len(services))
	for _, s := range services {
		result[s.ID] = s
	}
	return result
}

func sortServices(services []service) {
	slices.SortFunc(services, func(a, b service) int { return cmp.Compare(a.ID, b.ID) })
}

type proxyCommand struct {
	args  []string
	after map[string]any
}

func enabled(value any) bool { return value == float64(1) || value == true }

func endpoint(d map[string]any, prefix string) (string, int) {
	host, _ := d[prefix+"Proxy"].(string)
	port, _ := d[prefix+"Port"].(float64)
	return host, int(port)
}

func validateChanges(changes []change) error {
	for _, c := range changes {
		if _, err := proxyCommands(c); err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
	}
	return nil
}

func proxyCommands(c change) ([]proxyCommand, error) {
	from, to := clone(c.Before), clone(c.After)
	for _, prefix := range []string{"HTTP", "HTTPS"} {
		if enabled(from[prefix+"ProxyAuthenticated"]) || from[prefix+"User"] != nil || from[prefix+"Password"] != nil {
			return nil, errors.New("暂不接管带认证的系统代理，避免凭据进入命令参数；请使用应用专用代理接入")
		}
		for _, suffix := range []string{"Enable", "Proxy", "Port"} {
			delete(from, prefix+suffix)
			delete(to, prefix+suffix)
		}
	}
	for _, key := range extraEnableKeys {
		delete(from, key)
		delete(to, key)
	}
	if !equal(from, to) {
		return nil, errors.New("networksetup 不支持此项代理字段变更，已保留原设置")
	}
	var commands []proxyCommand
	state := clone(c.Before)
	appendCommand := func(args []string, updates map[string]any) {
		for key, value := range updates {
			state[key] = value
		}
		commands = append(commands, proxyCommand{args: args, after: clone(state)})
	}
	toggle := func(flag, key string, wantOn bool) {
		if enabled(state[key]) == wantOn {
			return
		}
		word, value := "off", float64(0)
		if wantOn {
			word, value = "on", 1
		}
		appendCommand([]string{flag, c.Name, word}, map[string]any{key: value})
	}
	for _, p := range []struct{ prefix, set, toggle string }{
		{"HTTP", "-setwebproxy", "-setwebproxystate"},
		{"HTTPS", "-setsecurewebproxy", "-setsecurewebproxystate"},
	} {
		oldHost, oldPort := endpoint(state, p.prefix)
		host, port := endpoint(c.After, p.prefix)
		wantOn := enabled(c.After[p.prefix+"Enable"])
		if port < 0 || port > 65535 || wantOn && (host == "" || port == 0) {
			return nil, errors.New("代理地址或端口无效")
		}
		if host != oldHost || port != oldPort {
			appendCommand([]string{p.set, c.Name, host, strconv.Itoa(port)}, map[string]any{
				p.prefix + "Proxy": host, p.prefix + "Port": float64(port), p.prefix + "Enable": float64(1),
			})
		}
		toggle(p.toggle, p.prefix+"Enable", wantOn)
	}
	for _, p := range []struct{ key, toggle string }{
		{"ProxyAutoConfigEnable", "-setautoproxystate"},
		{"ProxyAutoDiscoveryEnable", "-setproxyautodiscovery"},
		{"SOCKSEnable", "-setsocksfirewallproxystate"},
	} {
		toggle(p.toggle, p.key, enabled(c.After[p.key]))
	}
	if !equal(state, c.After) {
		return nil, errors.New("无法无损规划代理设置，未执行命令")
	}
	return commands, nil
}

func commandService(c change, expected map[string]any) (service, error) {
	services, err := readServices()
	if err != nil {
		return service{}, err
	}
	var found *service
	names := 0
	for i := range services {
		s := &services[i]
		if !s.Unlisted && s.Name == c.Name {
			names++
		}
		if s.ID == c.ID {
			found = s
		}
	}
	if found == nil || found.Unlisted || found.Name != c.Name || names != 1 {
		return service{}, errors.New("网络服务或位置已变化，未覆盖设置；请回到原网络位置后重试恢复")
	}
	if !equal(found.Proxies, expected) {
		return service{}, errors.New("网络设置已在 aicat 外变化，保留现状与恢复记录")
	}
	return *found, nil
}

func applyChanges(changes []change, checkpoint func(string, *writeProgress) error) error {
	if err := validateChanges(changes); err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := commandService(c, c.Before); err != nil {
			return err
		}
	}
	for _, c := range changes {
		commands, _ := proxyCommands(c)
		expected := c.Before
		for _, command := range commands {
			current, err := commandService(c, expected)
			if err != nil {
				return err
			}
			if err := checkpoint(c.ID, &writeProgress{Current: current.Proxies, Pending: command.after}); err != nil {
				return err
			}
			if _, err := commandService(c, current.Proxies); err != nil {
				return err
			}
			commandErr := runNetworksetup(command.args)
			after, readErr := commandService(c, command.after)
			if readErr != nil {
				return errors.Join(commandErr, fmt.Errorf("networksetup %s 写入后核验失败: %w", command.args[0], readErr))
			}
			if err := checkpoint(c.ID, &writeProgress{Current: after.Proxies}); err != nil {
				return errors.Join(commandErr, err)
			}
			if commandErr != nil {
				return commandErr
			}
			expected = after.Proxies
		}
	}
	return nil
}
