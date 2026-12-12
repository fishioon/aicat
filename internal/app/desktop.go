//go:build !nogui

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/gateway"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/systemproxy"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
)

// Desktop is the typed boundary between the web UI and desktop services.
// MyGo generates its TypeScript client; view modules depend only on host.ts.
type Desktop struct{ app *application }

var errNotReady = errors.New("应用尚未就绪或正在退出")

func (d *Desktop) available() bool {
	return d.app.ready.Load() && !d.app.quitting.Load()
}

// DesktopState is a coherent snapshot of settings and live desktop state.
type DesktopState struct {
	ProvidersRevision uint64 `json:"providersRevision"`
	StateChange

	ExtensionInstallation channelplugin.Operation   `json:"extensionInstallation"`
	MCPTokenPath          string                    `json:"mcpTokenPath"`
	Preferences           config.Preferences        `json:"preferences"`
	Language              string                    `json:"language"`
	TrafficEnabled        bool                      `json:"trafficEnabled"`
	Extensions            []extension.State         `json:"extensions"`
	MessageChannels       map[string]messages.State `json:"messageChannels"`
	Recording             bool                      `json:"recording"`
	CaptureStarted        bool                      `json:"captureStarted"`
	PinnedDomains         []string                  `json:"pinnedDomains"`
	Gateway               gateway.Status            `json:"gateway"`
	Addresses             []string                  `json:"addresses"`
	Certificate           certificate.Status        `json:"certificate"`
	CertificateError      string                    `json:"certificateError"`
	Proxy                 systemproxy.Status        `json:"proxy"`
	Domains               []string                  `json:"domains"`
	Providers             []provider.Provider       `json:"providers"`
	Production            bool                      `json:"production"`
}

// Each event includes all list revisions so coalesced notifications are safe.
type StateChange struct {
	RoomsRevision     uint64            `json:"roomsRevision"`
	SchedulesRevision uint64            `json:"schedulesRevision"`
	RecordsRevision   map[string]uint64 `json:"recordsRevision"`
	Revision          uint64            `json:"revision"`
}

var DesktopChanged = mygo.NewEvent[StateChange]("desktop:changed")

type DesktopIntent struct {
	Route   TrayRoute `json:"route,omitempty"`
	Problem string    `json:"problem,omitempty"`
}

var DesktopIntentSent = mygo.NewEvent[DesktopIntent]("desktop:intent")

// State reads the current settings and OS status. It starts no services.
func (d *Desktop) State(ctx context.Context) (DesktopState, error) {
	a := d.app
	a.mu.Lock()
	defer a.mu.Unlock()
	if !d.available() || a.pending.Load() {
		return DesktopState{}, errNotReady
	}
	change := a.stateChange()
	cfg, err := config.Load(a.r.home)
	if err != nil {
		return DesktopState{}, err
	}
	if time.Since(a.checkedAt) > 10*time.Second {
		a.certificate, a.certificateError = a.r.connection.inspect(ctx)
		a.checkedAt = time.Now()
	}
	addresses, _ := listenaddr.Addresses()
	extensions, channels := a.r.extensions.Snapshot(cfg)
	providers, providersRevision := a.r.providers.Snapshot()
	return DesktopState{
		StateChange: change,
		Preferences: cfg.UI, Language: mygo.App.Locale(), Production: !mygo.IsDev(),
		Extensions: extensions, MessageChannels: channels, ExtensionInstallation: a.r.extensions.SourceInstallation(),
		MCPTokenPath: filepath.Join(a.r.home, "mcp-token"), Providers: providers, ProvidersRevision: providersRevision,
		TrafficEnabled: a.r.extensions.Enabled(trafficID), Recording: a.recording, CaptureStarted: a.captureStarted,
		PinnedDomains: cfg.Traffic.PinnedDomains, Domains: a.r.interception.list(),
		Gateway: a.r.gateway.Status(), Addresses: addresses, Proxy: a.r.connection.status(),
		Certificate: a.certificate, CertificateError: errorText(a.certificateError),
	}, nil
}
func (d *Desktop) mutate(ctx context.Context, operation func() error) error {
	a := d.app
	defer a.notifyState()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.available() || a.pending.Load() {
		return errNotReady
	}
	return operation()
}

func (a *application) stateChange() StateChange {
	return StateChange{Revision: a.revision.Load(), RoomsRevision: a.r.extensions.RoomsRevision(), SchedulesRevision: a.schedulesRevision.Load(), RecordsRevision: a.r.extensions.RecordRevisions()}
}
func (a *application) notifyState() {
	a.revision.Add(1)
	a.notifyActivity()
}
func (a *application) notifyActivity() {
	if !a.ready.Load() || a.quitting.Load() {
		return
	}
	_ = DesktopChanged.Broadcast(a.stateChange())
	if a.previewNotify != nil {
		a.previewNotify()
	}
}

// SetPreferences persists language and theme before applying either.
func (d *Desktop) SetPreferences(ctx context.Context, p config.Preferences) error {
	return d.mutate(ctx, func() error {
		if err := config.SetPreferences(d.app.r.home, p); err != nil {
			return err
		}
		d.app.applyPreferences(p)
		d.app.updateTray()
		return nil
	})
}

// SetExtensionEnabled turns a built-in extension on or off. One that decrypts
// HTTPS is turned on only once the root certificate is trusted; its client
// would otherwise refuse the connection.
func (d *Desktop) SetExtensionEnabled(ctx context.Context, id string, enabled bool) error {
	return d.mutate(ctx, func() error {
		a := d.app
		err := a.r.extensions.SetEnabled(id, enabled, func() error {
			status, err := a.r.connection.inspect(ctx)
			if err != nil {
				return err
			}
			if !status.Trusted {
				return errors.New("请先安装并信任本机证书")
			}
			return nil
		})
		if err != nil {
			return err
		}
		if id == trafficID {
			a.applyRecording(a.recording)
		}
		return nil
	})
}

// SyncProviderModels asks a saved provider for its model list again and waits
// for the answer. It holds no desktop lock while the vendor answers.
func (d *Desktop) SyncProviderModels(ctx context.Context, id string) error {
	a := d.app
	if !d.available() || a.pending.Load() {
		return errNotReady
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return a.r.providers.Sync(ctx, id)
}
func (d *Desktop) SetRecording(ctx context.Context, enabled bool) error {
	return d.mutate(ctx, func() error {
		a := d.app
		if !a.r.extensions.Enabled(trafficID) {
			return errors.New("流量功能已关闭")
		}
		a.applyRecording(enabled)
		return nil
	})
}
func (d *Desktop) SetDomainPins(ctx context.Context, values []string) error {
	return d.mutate(ctx, func() error { return config.SetPinnedDomains(d.app.r.home, values) })
}
func (d *Desktop) SetListener(ctx context.Context, address string) error {
	return d.mutate(ctx, func() error {
		a := d.app
		err := a.r.connection.rebind(ctx, a.r.gateway, address)
		a.updateTray()
		return err
	})
}
func (d *Desktop) SetDecryptionDomain(ctx context.Context, host string, enabled bool) error {
	return d.mutate(ctx, func() error { return d.app.r.interception.set(host, enabled) })
}

// SaveProvider adds a model vendor or changes a saved one, and returns its
// ID. An empty key keeps the saved one; keys are never returned to the page.
//
// A new endpoint or key is checked by asking the vendor for its model list,
// holding no desktop lock while it answers; without a list it is not saved.
func (d *Desktop) SaveProvider(ctx context.Context, in provider.Input) (string, error) {
	a := d.app
	if !d.available() || a.pending.Load() {
		return "", errNotReady
	}
	defer a.notifyState()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return a.r.providers.Save(ctx, in)
}

// SetProviderModels saves which of a provider's listed models agents are
// offered: in the gateway's model list, Codex's and bare model names.
func (d *Desktop) SetProviderModels(ctx context.Context, id string, models []string) error {
	return d.mutate(ctx, func() error { return d.app.r.providers.SetEnabled(id, models) })
}

// OpenLink opens a web page in the user's browser, such as the page where a
// vendor issues keys.
func (d *Desktop) OpenLink(ctx context.Context, link string) error {
	if !strings.HasPrefix(link, "https://") {
		return errors.New("只能打开 https 链接")
	}
	return mygo.Shell.OpenExternal(link)
}
func (d *Desktop) DeleteProvider(ctx context.Context, id string) error {
	return d.mutate(ctx, func() error { return d.app.r.providers.Delete(id) })
}
func (d *Desktop) SetSystemProxy(ctx context.Context, enabled bool) error {
	return d.mutate(ctx, func() error {
		err := d.app.r.connection.set(enabled)
		d.app.updateTray()
		return err
	})
}
func (d *Desktop) InstallCertificate(ctx context.Context) error {
	return d.mutate(ctx, func() error {
		d.app.checkedAt = time.Time{}
		deadline, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return d.app.r.connection.install(deadline)
	})
}
func (d *Desktop) DeleteCertificate(ctx context.Context) error {
	return d.mutate(ctx, func() error { d.app.checkedAt = time.Time{}; return d.app.r.connection.deleteCertificate(ctx) })
}
func (d *Desktop) RecheckCertificate(ctx context.Context) error {
	return d.mutate(ctx, func() error { d.app.checkedAt = time.Time{}; return nil })
}
func (d *Desktop) OpenKeychain(ctx context.Context) error {
	return d.mutate(ctx, openCertificateKeychain)
}
func (d *Desktop) ExportCertificate(ctx context.Context) error {
	return d.mutate(ctx, func() error {
		path, err := chooseCertificateExport(mygo.CallerWindow(ctx))
		if err != nil || path == "" {
			return err
		}
		return d.app.r.connection.exportCertificate(path)
	})
}
func (d *Desktop) CopyText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return mygo.Clipboard.Write(transfer.TextData(text))
}
func (d *Desktop) ExportTraffic(ctx context.Context, ids []traffic.ID) error {
	return d.mutate(ctx, func() error {
		items := []traffic.Summary{}
		for _, id := range ids {
			record, err := d.app.r.traffic.Get(ctx, id)
			if err == nil {
				items = append(items, record.Summary)
			}
		}
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		path, err := chooseTrafficExport(mygo.CallerWindow(ctx))
		if err != nil || path == "" {
			return err
		}
		return os.WriteFile(path, b, 0600)
	})
}
func (d *Desktop) RequestCURL(ctx context.Context, id traffic.ID) (string, error) {
	record, err := d.app.r.traffic.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if record.Tunnel || record.RequestReceived.Body.State != "complete" {
		return "", errors.New("请求正文不完整")
	}
	body, err := d.app.r.traffic.OpenBody(ctx, record.RequestReceived.Body.ID)
	if err != nil {
		return "", err
	}
	defer body.Reader.Close()
	return curlRequest(record.RequestReceived, body.Reader)
}

// Usage sums the model calls of a period: "today", "7d" or "30d".
func (d *Desktop) Usage(ctx context.Context, period string) (usage.Report, error) {
	if err := ctx.Err(); err != nil {
		return usage.Report{}, err
	}
	sum, err := d.app.r.usage.Summary(period, time.Now())
	sum.Name(d.app.r.providers.Name)
	return sum, err
}
func (d *Desktop) Record(ctx context.Context, id traffic.ID) (traffic.Record, error) {
	return d.app.r.traffic.Get(ctx, id)
}

type BodySnapshot struct {
	Info traffic.BodyInfo `json:"info"`
	Data []byte           `json:"data"`
}

func (d *Desktop) Body(ctx context.Context, id traffic.BodyID) (BodySnapshot, error) {
	body, err := d.app.r.traffic.OpenBody(ctx, id)
	if err != nil {
		return BodySnapshot{}, err
	}
	defer body.Reader.Close()
	data, err := io.ReadAll(body.Reader)
	return BodySnapshot{Info: body.Info, Data: data}, err
}
func (d *Desktop) ClearTraffic(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.app.r.traffic.Clear()
}

var trafficViews atomic.Int32

// Caller holds a.mu. Disabling traffic pauses capture without losing the user's choice.
func (a *application) applyRecording(recording bool) {
	a.recording = recording
	active := recording && a.r.extensions.Enabled(trafficID)
	a.captureStarted = a.captureStarted || active
	a.r.capture.SetRecording(active)
	a.updateTray()
}
