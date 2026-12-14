//go:build !nogui

package app

import (
	"context"
	"math"
	goruntime "runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/fishioon/aicat/assets"
	"github.com/fishioon/aicat/internal/listenaddr"
)

type trayState struct {
	Recording, Enabled, Taken, Recovery, Supported bool
	ProxyLabel, Problem, Addr, Language            string
}

type TrayRoute string

const (
	TrayConnect     TrayRoute = "connect"
	TrayExtensions  TrayRoute = "extensions"
	TrayGeneral     TrayRoute = "general"
	TrayProxy       TrayRoute = "proxy"
	TrayToggleProxy TrayRoute = "toggle-proxy"
)

var trayMenuLabels = map[string]string{
	"open": "打开 aicat", "proxy-settings": "代理设置…", "copy-address": "复制代理地址",
	"listener-settings": "代理设置…", "connect": "接入 Agent…", "extensions": "扩展管理…",
	"settings": "设置…", "help": "帮助", "manual": "使用文档…", "feedback": "反馈问题…", "quit": "退出 aicat",
}

func (a *application) createTray() error {
	frames, duration, err := assets.LoadTrayAnimation()
	if err != nil {
		return err
	}
	a.trayIcons = [2][]byte{frames[0], frames[len(frames)-1]}
	var icon *mygo.MenuIcon
	if goruntime.GOOS != "windows" {
		if icon, err = mygo.NewMenuIcon(assets.TrayIcon, true); err != nil {
			return err
		}
	}
	page := func(route TrayRoute) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { a.showWindowWithIntent(DesktopIntent{Route: route}) }
	}
	link := func(url string) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { go func() { _ = mygo.Shell.OpenExternal(url) }() }
	}
	a.trayToggle = &mygo.MenuItem{ID: "capture", Label: tr("采集流量"), Type: mygo.MenuItemCheckbox, Click: func(*mygo.MenuItem, *mygo.Window) { go a.toggleRecording() }}
	a.trayMenu = mygo.NewMenu([]*mygo.MenuItem{
		{ID: "open", Icon: icon, Label: tr("打开 aicat"), Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		mygo.Separator(),
		a.trayToggle,
		{ID: "proxy", Submenu: []*mygo.MenuItem{
			{ID: "proxy-toggle", Click: page(TrayToggleProxy)},
			{ID: "proxy-settings", Label: tr("代理设置…"), Click: page(TrayProxy)},
		}},
		{ID: "listener", Submenu: []*mygo.MenuItem{
			{ID: "copy-address", Label: tr("复制代理地址"), Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() {
					_ = a.service.CopyText(context.Background(), "http://"+listenaddr.ClientAddress(a.r.gateway.Status().Addr))
				}()
			}},
			{ID: "listener-settings", Label: tr("代理设置…"), Click: page(TrayProxy)},
		}},
		mygo.Separator(),
		{ID: "connect", Label: tr("接入 Agent…"), Click: page(TrayConnect)},
		{ID: "extensions", Label: tr("扩展管理…"), Click: page(TrayExtensions)},
		{ID: "settings", Label: tr("设置…"), Accelerator: "CmdOrCtrl+,", Click: page(TrayGeneral)},
		mygo.Separator(),
		{ID: "help", Label: tr("帮助"), Submenu: []*mygo.MenuItem{
			{ID: "manual", Label: tr("使用文档…"), Click: link("https://github.com/fishioon/aicat#readme")},
			{ID: "feedback", Label: tr("反馈问题…"), Click: link("https://github.com/fishioon/aicat/issues")},
		}},
		{ID: "quit", Label: tr("退出 aicat"), Role: mygo.RoleQuit, Accelerator: "CmdOrCtrl+Q"},
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "ai.netcat.aicat.tray", Icon: a.trayIcons[0], IconIsTemplate: true, ToolTip: "aicat"})
	if err != nil {
		return err
	}
	a.tray = tray
	a.trayMotion = &trayIconMotion{tray: tray, frames: frames, duration: duration, observe: trayMotionObserver(a)}
	a.updateTray()
	tray.SetMenu(a.trayMenu)
	tray.OnClick(tray.PopUpMenu)
	return nil
}

func (a *application) updateTray() {
	if a.tray == nil {
		return
	}
	proxy := a.r.connection.status()
	taken := proxy.Enabled && proxy.Problem == "" && a.r.gateway.Status().State == "ready"
	label := "系统代理：未接管"
	if taken {
		label = "系统代理：已接管"
	}
	enabled := a.r.extensions.Enabled(trafficID)
	next := trayState{a.recording, enabled, taken, proxy.Recovery, proxy.Supported, label, proxy.Problem, a.r.gateway.Status().Addr, mygo.App.Locale()}
	a.trayToggle.SetChecked(enabled && a.recording)
	a.trayToggle.SetEnabled(enabled && !a.pending.Load())
	if a.trayState != nil && *a.trayState == next {
		return
	}
	previous := a.trayState
	a.trayState = &next
	a.trayToggle.SetLabel(tr("采集流量"))
	proxyItem := a.trayMenu.ItemByID("proxy")
	proxyItem.SetLabel(tr(label))
	proxyItem.SetSubtitle(tr(proxy.Problem))
	toggle := a.trayMenu.ItemByID("proxy-toggle")
	action := "启用系统代理…"
	if proxy.Enabled && proxy.Problem == "" {
		action = "关闭系统代理"
	} else if proxy.Recovery {
		action = "处理代理设置…"
	}
	toggle.SetLabel(tr(action))
	toggle.SetEnabled(proxy.Supported && !proxy.OwnedElsewhere)
	a.trayMenu.ItemByID("listener").SetLabel(tr("监听于 ") + next.Addr)
	for id, text := range trayMenuLabels {
		a.trayMenu.ItemByID(id).SetLabel(tr(text))
	}
	if previous == nil {
		a.trayMotion.rest(taken)
	} else if previous.Taken != taken {
		a.trayMotion.transition(taken)
	}
	a.tray.SetToolTip("aicat · " + tr(label))
}

type trayIconMotion struct {
	tray       *mygo.Tray
	frames     [][]byte
	duration   time.Duration
	generation atomic.Uint64
	running    atomic.Uint64
	frame      atomic.Int32
	observe    func(int, uint64)
}

func (m *trayIconMotion) endpoint(active bool) int {
	if active {
		return len(m.frames) - 1
	}
	return 0
}

func (m *trayIconMotion) stop() {
	m.generation.Add(1)
	m.running.Store(0)
}

func (m *trayIconMotion) rest(active bool) {
	m.stop()
	m.display(m.endpoint(active), m.generation.Load())
}

func (m *trayIconMotion) display(frame int, generation uint64) {
	mygo.RunOnMain(func() {
		if m.generation.Load() != generation {
			return
		}
		if int(m.frame.Load()) != frame {
			if err := m.tray.SetIcon(m.frames[frame], true); err != nil {
				m.running.CompareAndSwap(generation, 0)
				return
			}
			m.frame.Store(int32(frame))
		}
		if m.observe != nil {
			m.observe(frame, generation)
		}
	})
}

func (m *trayIconMotion) transition(active bool) {
	generation := m.generation.Add(1)
	from, to := int(m.frame.Load()), m.endpoint(active)
	if from == to || mygo.Theme.Preferences().ReduceMotion {
		m.running.Store(0)
		m.display(to, generation)
		return
	}
	m.running.Store(generation)
	m.display(from, generation)
	go func() {
		ticker := time.NewTicker(time.Second / 60)
		defer ticker.Stop()
		start := time.Now()
		for now := range ticker.C {
			if m.generation.Load() != generation {
				return
			}
			progress := min(1, float64(now.Sub(start))/float64(m.duration))
			frame := int(math.Round(float64(from) + float64(to-from)*(1-math.Cos(math.Pi*progress))/2))
			m.display(frame, generation)
			if progress == 1 {
				m.running.CompareAndSwap(generation, 0)
				return
			}
		}
	}()
}
