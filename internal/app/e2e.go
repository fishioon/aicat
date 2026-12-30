//go:build !nogui && e2e

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/fileio"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/osfixture"
	"github.com/fishioon/aicat/ui"
)

func (d *Desktop) ReadRoomByID(ctx context.Context, id string) (messages.RoomSummary, error) {
	return withReady(d, func() (messages.RoomSummary, error) { return d.app.r.extensions.ReadRoomByID(ctx, id) })
}
func (d *Desktop) InstallChannelPackage(ctx context.Context, descriptor channelplugin.Descriptor) error {
	return d.readyNotify(func() error { return d.app.r.extensions.InstallChannelPackage(ctx, descriptor) })
}

func e2eExportPath(name string) (string, error) {
	cancel := false
	if err := osfixture.Update(func(s map[string]json.RawMessage) error { cancel = osfixture.Bool(s, "cancelExport"); return nil }); err != nil || cancel {
		return "", err
	}
	p := os.Getenv("AICAT_E2E_OS_STATE")
	if !filepath.IsAbs(p) {
		return "", errors.New("missing isolated OS fixture path")
	}
	return filepath.Join(filepath.Dir(p), name), nil
}

func chooseCertificateExport(*mygo.Window) (string, error) { return e2eExportPath("aicat-root-ca.pem") }
func chooseTrafficExport(*mygo.Window) (string, error)     { return e2eExportPath("aicat-traffic.json") }
func backgroundRun() bool                                  { return os.Getenv("AICAT_E2E_BACKGROUND") != "" }
func openCertificateKeychain() error {
	return osfixture.Update(func(s map[string]json.RawMessage) error { s["keychainOpened"] = json.RawMessage("true"); return nil })
}
func postEventAccess(bundleID string, request bool) (bool, error) {
	var allowed bool
	err := osfixture.Update(func(s map[string]json.RawMessage) error {
		if request {
			if bundleID != "com.tencent.WeWorkMac" {
				return errors.New("unexpected simulated keyboard target")
			}
			s["postEventRequested"] = json.RawMessage("true")
		}
		allowed = !osfixture.Bool(s, "denyPostEvent")
		return nil
	})
	return allowed, err
}
func openAccessibility() error {
	return osfixture.Update(func(s map[string]json.RawMessage) error {
		s["accessibilityOpened"] = json.RawMessage("true")
		return nil
	})
}
func openFilesAndFolders() error {
	return osfixture.Update(func(s map[string]json.RawMessage) error {
		s["filesAndFoldersOpened"] = json.RawMessage("true")
		return nil
	})
}
func automationMenus(a *application) []*mygo.MenuItem {
	return []*mygo.MenuItem{{Label: "E2E", Submenu: []*mygo.MenuItem{
		{Label: "关闭窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.win.Close() }},
		{Label: "打开窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		{Label: "打开托盘菜单", Click: func(*mygo.MenuItem, *mygo.Window) { a.trayMenu.PopupAt(a.win, 180, 160) }},
		{Label: "暂停或继续", Click: func(*mygo.MenuItem, *mygo.Window) { go a.toggleRecording() }},
		{Label: "退出应用", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}}}
}

type trayFrameEvent struct {
	Frame      int    `json:"frame"`
	Generation uint64 `json:"generation"`
	AtMS       int64  `json:"atMs"`
}
type trayFrameTrace struct {
	mu     sync.Mutex
	frames []trayFrameEvent
}

var trayMotionTraces sync.Map

func trayMotionObserver(a *application) func(int, uint64) {
	trace := &trayFrameTrace{}
	trayMotionTraces.Store(a, trace)
	return func(frame int, generation uint64) {
		trace.mu.Lock()
		defer trace.mu.Unlock()
		if len(trace.frames) == 512 {
			trace.frames = append([]trayFrameEvent(nil), trace.frames[256:]...)
		}
		trace.frames = append(trace.frames, trayFrameEvent{frame, generation, time.Now().UnixMilli()})
	}
}

func (a *application) previewTray(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.ready.Load() || a.trayMenu == nil {
		http.Error(w, "not ready", 503)
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Action string `json:"action"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in) != nil {
			http.Error(w, "invalid action", 400)
			return
		}
		switch in.Action {
		case "refresh":
			a.updateTray()
		case "capture":
			if !a.trayToggle.IsEnabled() {
				http.Error(w, "disabled", 409)
				return
			}
			a.trayToggle.Click(a.trayToggle, nil)
		default:
			http.Error(w, "invalid action", 400)
			return
		}
	} else if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	type item struct {
		ID      string            `json:"id"`
		Label   string            `json:"label"`
		Type    mygo.MenuItemType `json:"type"`
		Checked bool              `json:"checked"`
		Enabled bool              `json:"enabled"`
		Submenu []item            `json:"submenu,omitempty"`
	}
	var items func([]*mygo.MenuItem) []item
	items = func(entries []*mygo.MenuItem) []item {
		res := make([]item, 0, len(entries))
		for _, e := range entries {
			res = append(res, item{e.ID, e.Label, e.Type, e.IsChecked(), e.IsEnabled(), items(e.Submenu)})
		}
		return res
	}
	index := 0
	if a.trayState.Taken {
		index = 1
	}
	var trace []trayFrameEvent
	if v, ok := trayMotionTraces.Load(a); ok {
		log := v.(*trayFrameTrace)
		log.mu.Lock()
		trace = append(trace, log.frames...)
		log.mu.Unlock()
	}
	m, frame := a.trayMotion, int(a.trayMotion.frame.Load())
	w.Header().Set("Content-Type", "application/json")
	_ = previewEncode(w, map[string]any{
		"items": items(a.trayMenu.Items()), "taken": a.trayState.Taken, "icon": a.trayIcons[index],
		"frame": frame, "currentIcon": m.frames[frame], "frameCount": len(m.frames),
		"animating": m.running.Load() != 0, "generation": m.generation.Load(),
		"durationMs": m.duration.Milliseconds(), "trace": trace, "reduceMotion": mygo.Theme.Preferences().ReduceMotion,
	})
}

func desktopPreview(desktop *Desktop) (func(), error) {
	path := os.Getenv("AICAT_E2E_PREVIEW")
	if path == "" {
		return func() {}, nil
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var b [24]byte
	if _, err = rand.Read(b[:]); err != nil {
		listener.Close()
		return nil, err
	}
	token := hex.EncodeToString(b[:])
	var events kit.Notifier
	desktop.app.previewNotify = events.Notify
	mux := http.NewServeMux()
	mux.HandleFunc("/tray", desktop.app.previewTray)
	mux.Handle("/", protocol.FileServer(ui.Files()))
	mux.HandleFunc("/diagnostics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = previewEncode(w, map[string]int32{"trafficSubscriptions": trafficViews.Load()})
	})
	mux.HandleFunc("/rpc", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", 405)
			return
		}
		if !desktop.app.ready.Load() {
			http.Error(w, "not ready", 503)
			return
		}
		var req struct {
			Method string            `json:"method"`
			Args   []json.RawMessage `json:"args"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if req.Method == "Desktop.WatchTraffic" {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_ = desktop.watchTraffic(r.Context(), func(batch TrafficBatch) error {
				if err := previewEncode(w, batch); err != nil {
					return err
				}
				return http.NewResponseController(w).Flush()
			})
			return
		}
		value, err := previewCall(r.Context(), desktop, req.Method, req.Args)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(400)
			_ = previewEncode(w, map[string]string{"error": err.Error()})
			return
		}
		_ = previewEncode(w, value)
	})
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		ch := make(chan struct{}, 1)
		ch <- struct{}{}
		defer events.Subscribe(func() {
			select {
			case ch <- struct{}{}:
			default:
			}
		})()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				if previewEncode(w, desktop.app.stateChange()) != nil || http.NewResponseController(w).Flush() != nil {
					return
				}
			}
		}
	})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path == "/rpc" || r.URL.Path == "/events" || r.URL.Path == "/diagnostics" || r.URL.Path == "/tray") && (r.Header.Get("X-Aicat-Preview") != token || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host)) {
			http.Error(w, "unauthorized", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})}
	if err = fileio.ReplaceCache(path, []byte("http://"+listener.Addr().String()+"/?token="+token)); err != nil {
		listener.Close()
		return nil, err
	}
	go server.Serve(listener)
	return func() { _ = server.Close() }, nil
}

func previewCall(ctx context.Context, desktop *Desktop, name string, raw []json.RawMessage) (result any, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("preview call: %v", v)
		}
	}()
	methodName, ok := strings.CutPrefix(name, "Desktop.")
	if !ok {
		return nil, fmt.Errorf("unknown service")
	}
	method := reflect.ValueOf(desktop).MethodByName(methodName)
	if !method.IsValid() {
		return nil, fmt.Errorf("unknown method")
	}
	typ := method.Type()
	if typ.NumIn() != len(raw)+1 {
		return nil, fmt.Errorf("wrong argument count")
	}
	args := []reflect.Value{reflect.ValueOf(ctx)}
	for i, data := range raw {
		arg := reflect.New(typ.In(i + 1))
		if err := jsonv2.Unmarshal(data, arg.Interface(), json.FormatDurationAsNano(true)); err != nil {
			return nil, err
		}
		args = append(args, arg.Elem())
	}
	values := method.Call(args)
	if len(values) > 0 {
		if last := values[len(values)-1]; last.Type().Implements(reflect.TypeFor[error]()) {
			if !last.IsNil() {
				return nil, last.Interface().(error)
			}
			values = values[:len(values)-1]
		}
	}
	if len(values) != 0 {
		return values[0].Interface(), nil
	}
	return nil, nil
}

func previewEncode(w http.ResponseWriter, value any) error {
	if err := jsonv2.MarshalWrite(w, value, json.FormatDurationAsNano(true), jsontext.EscapeForJS(true)); err != nil {
		return err
	}
	_, err := w.Write([]byte{'\n'})
	return err
}
