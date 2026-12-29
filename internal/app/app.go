//go:build !nogui

package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/fishioon/aicat/assets"
	"github.com/fishioon/aicat/internal/app/locales"
	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/workscreen"
)

type application struct {
	service           *Desktop
	ready, quitting   atomic.Bool
	pending, restart  atomic.Bool
	revision          atomic.Uint64
	schedulesRevision atomic.Uint64
	previewNotify     func()
	trayState         *trayState
	trayIcons         [2][]byte
	trayMotion        *trayIconMotion
	r                 *runtime
	win               *mygo.Window
	tray              *mygo.Tray
	trayMenu          *mygo.Menu
	trayToggle        *mygo.MenuItem
	mu                sync.Mutex
	recording         bool
	captureStarted    bool
	connection        atomic.Pointer[connection]
	localeOverride    bool
	certificate       certificate.Status
	certificateError  error
	checkedAt         time.Time
}

func tr(s string) string { return locales.Text(s) }

func Version(fallback string) string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return fallback
}

func Run(o Options, version string) error {
	inheritedPath := os.Getenv("PATH")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &application{localeOverride: os.Getenv("MYGO_LOCALE") != ""}
	a.service = &Desktop{app: a}
	if !a.localeOverride {
		if err := os.Setenv("MYGO_LOCALE", "zh-Hans"); err != nil {
			return err
		}
	}
	mygo.App.SetLanguages("zh-Hans", "en")
	mygo.App.SetName("aicat")
	mygo.App.SetVersion(version)
	mygo.Bind(a.service)
	mygo.App.SetMenu(mygo.NewMenu(append([]*mygo.MenuItem{{Role: mygo.RoleAppMenu}, {Role: mygo.RoleFileMenu}, {Role: mygo.RoleEditMenu}, {Role: mygo.RoleWindowMenu}}, automationMenus(a)...)))
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			a.quitting.Store(true)
			cancel()
			if conn := a.connection.Load(); conn != nil {
				if err := conn.prepareQuit(); err != nil {
					slog.Error("restore system proxy at session end", "err", err)
				}
			}
			return
		}
		if a.quitting.Load() {
			return
		}
		if !a.ready.Load() {
			a.quitting.Store(true)
			cancel()
			return
		}
		e.PreventDefault()
		if !a.pending.CompareAndSwap(false, true) {
			return
		}
		go func() {
			a.mu.Lock()
			err := workscreen.Change(context.Background(), "stop", "")
			if err == nil {
				err = a.r.connection.prepareQuit()
			}
			a.mu.Unlock()
			if err != nil {
				a.restart.Store(false)
				a.pending.Store(false)
				if !a.quitting.Load() {
					a.notifyState()
					a.showWindowWithIntent(DesktopIntent{Problem: err.Error()})
				}
				return
			}
			a.quitting.Store(true)
			if a.restart.Load() {
				// Release the listener before MyGo launches the replacement process.
				a.r.cancel()
				<-a.r.done
				args := []string{"--home", o.Home}
				if o.Intercept != nil {
					args = append(args, "--intercept="+strings.Join(o.Intercept, ","))
				}
				if !a.localeOverride {
					os.Unsetenv("MYGO_LOCALE")
				}
				// Do not pass removed search directories to the replacement process.
				_ = os.Setenv("PATH", inheritedPath)
				mygo.App.Relaunch(args...)
				return
			}
			mygo.App.Quit()
		}()
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if a.trayMotion != nil {
			a.trayMotion.stop()
		}
		if a.tray != nil {
			a.tray.Destroy()
		}
	})
	background := backgroundRun()
	if background {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	} else {
		mygo.App.OnActivate(func(bool) {
			a.showWindow()
			go func() { a.mu.Lock(); defer a.mu.Unlock(); a.updateTray() }()
		})
	}
	type startupResult struct {
		runtime     *runtime
		stopPreview func()
		err         error
	}
	result := make(chan startupResult, 1)
	var starting atomic.Bool
	var windowErr error
	mygo.App.WhenReady(func() {
		starting.Store(true)
		go func() {
			r, err := start(ctx, o)
			if err != nil {
				result <- startupResult{err: err}
				a.quitting.Store(true)
				mygo.App.Quit()
				return
			}
			a.connection.Store(r.connection)
			if ctx.Err() == nil {
				r.connection.startup()
			}
			a.r, a.recording, a.captureStarted = r, r.initialRecording, r.capture.Recording()
			r.extensions.OnChange(a.notifyState, a.notifyActivity)
			r.providers.OnChange(r.extensions.ModelsChanged)
			r.schedules.OnChange(func() { a.schedulesRevision.Add(1); a.notifyActivity() })
			stop, err := desktopPreview(a.service)
			result <- startupResult{runtime: r, stopPreview: stop, err: err}
			if err != nil {
				a.quitting.Store(true)
				mygo.App.Quit()
				return
			}
			if ctx.Err() != nil {
				return
			}
			mygo.RunOnMain(func() {
				a.applyPreferences(r.initialPreferences)
				if windowErr = a.createTray(); windowErr != nil {
					a.quitting.Store(true)
					mygo.App.Quit()
					return
				}
				a.ready.Store(true)
				a.win = mygo.NewWindow(mygo.WindowOptions{
					Title: "aicat", Width: 1180, Height: 900, MinWidth: 900, MinHeight: 600,
					TitleBarStyle: mygo.TitleBarHiddenInset, TitleBarHeight: 44,
					AutoHideMenuBar: goruntime.GOOS == "windows", URL: "/", Hidden: background,
				})
				if goruntime.GOOS == "windows" {
					if err := a.win.SetIcon(assets.WindowIcon); err != nil {
						slog.Warn("set Windows window icon", "err", err)
					}
				}
				if !background {
					a.win.OnReadyToShow(func() { a.win.Focus(); mygo.App.Focus() })
				}
				a.win.OnClose(func(e *mygo.CloseEvent) {
					if !a.quitting.Load() {
						e.PreventDefault()
						a.win.Hide()
					}
				})
			})
		}()
	})
	err := mygo.App.Run()
	cancel()
	if !starting.Load() {
		return err
	}
	started := <-result
	if started.stopPreview != nil {
		started.stopPreview()
	}
	if started.runtime != nil {
		err = errors.Join(err, started.runtime.close())
	}
	return errors.Join(err, started.err, windowErr)
}

func (a *application) showWindowWithIntent(intent DesktopIntent) {
	mygo.RunOnMain(func() {
		if a.win != nil {
			a.showWindow()
			if err := DesktopIntentSent.Emit(a.win, intent); err != nil {
				slog.Debug("notify desktop page of intent", "err", err)
			}
		}
	})
}

func (a *application) showWindow() {
	mygo.RunOnMain(func() {
		if a.win != nil {
			a.win.Show()
			if a.win.IsMinimized() {
				a.win.Restore()
			}
			a.win.Focus()
			mygo.App.Focus()
		}
	})
}

func (a *application) applyPreferences(p config.Preferences) {
	if !a.localeOverride {
		lang := p.Language
		if lang == "system" {
			lang = ""
		}
		mygo.App.SetLocale(lang)
	}
	mygo.Theme.SetSource(mygo.ThemeSource(p.Theme))
}

func (a *application) toggleRecording() {
	defer a.notifyState()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.r.extensions.Enabled(trafficID) && !a.pending.Load() {
		a.applyRecording(!a.recording)
		return
	}
	a.updateTray()
}
