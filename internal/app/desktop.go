//go:build !nogui

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/gateway"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/mcphub"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/scheduler"
	"github.com/fishioon/aicat/internal/systemproxy"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/fishioon/aicat/internal/workscreen"
)

type Desktop struct{ app *application }

var (
	errNotReady       = errors.New("应用尚未就绪或正在退出")
	DesktopChanged    = mygo.NewEvent[StateChange]("desktop:changed")
	DesktopIntentSent = mygo.NewEvent[DesktopIntent]("desktop:intent")
	trafficViews      atomic.Int32
)

type DesktopState struct {
	NPMRegistryURL    string `json:"npmRegistryURL"`
	NPMRegistry       string `json:"npmRegistry"`
	RoomDefaultAgent  string `json:"roomDefaultAgent"`
	ProvidersRevision uint64 `json:"providersRevision"`
	StateChange
	ExtensionInstallation channelplugin.Operation   `json:"extensionInstallation"`
	Preferences           config.Preferences        `json:"preferences"`
	Language              string                    `json:"language"`
	TrafficEnabled        bool                      `json:"trafficEnabled"`
	Extensions            []extension.State         `json:"extensions"`
	MessageChannels       map[string]messages.State `json:"messageChannels"`
	Recording             bool                      `json:"recording"`
	CaptureStarted        bool                      `json:"captureStarted"`
	PinnedDomains         []string                  `json:"pinnedDomains"`
	Gateway               gateway.Status            `json:"gateway"`
	SavedAddress          string                    `json:"savedAddress"`
	Addresses             []string                  `json:"addresses"`
	Certificate           certificate.Status        `json:"certificate"`
	CertificateError      string                    `json:"certificateError"`
	Proxy                 systemproxy.Status        `json:"proxy"`
	Domains               []string                  `json:"domains"`
	Providers             []provider.Provider       `json:"providers"`
	Production            bool                      `json:"production"`
}

type StateChange struct {
	RoomsRevision     uint64 `json:"roomsRevision"`
	SchedulesRevision uint64 `json:"schedulesRevision"`
	Revision          uint64 `json:"revision"`
}

type DesktopIntent struct {
	Route   TrayRoute `json:"route,omitempty"`
	Problem string    `json:"problem,omitempty"`
}

type BodySnapshot struct {
	Info traffic.BodyInfo `json:"info"`
	Data []byte           `json:"data"`
}

func (d *Desktop) available() bool { return d.app.ready.Load() && !d.app.quitting.Load() }

func withReady[T any](d *Desktop, fn func() (T, error)) (T, error) {
	if !d.available() {
		var zero T
		return zero, errNotReady
	}
	return fn()
}

func withReadyCtx[T any](d *Desktop, ctx context.Context, fn func() (T, error)) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	return withReady(d, fn)
}

func withReadyNotify[T any](d *Desktop, fn func() (T, error)) (T, error) {
	if !d.available() {
		var zero T
		return zero, errNotReady
	}
	defer d.app.notifyState()
	return fn()
}

func (d *Desktop) readyVoid(fn func() error) error {
	if !d.available() {
		return errNotReady
	}
	return fn()
}

func (d *Desktop) readyNotify(fn func() error) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return fn()
}

func (d *Desktop) mutate(ctx context.Context, op func() error) error {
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
	return op()
}

func (a *application) stateChange() StateChange {
	return StateChange{Revision: a.revision.Load(), RoomsRevision: a.r.extensions.RoomsRevision(), SchedulesRevision: a.schedulesRevision.Load()}
}
func (a *application) notifyState() { a.revision.Add(1); a.notifyActivity() }
func (a *application) notifyActivity() {
	if !a.ready.Load() || a.quitting.Load() {
		return
	}
	_ = DesktopChanged.Broadcast(a.stateChange())
	if a.previewNotify != nil {
		a.previewNotify()
	}
}
func (a *application) applyRecording(recording bool) {
	a.recording = recording
	active := recording && a.r.extensions.Enabled(trafficID)
	a.captureStarted = a.captureStarted || active
	a.r.capture.SetRecording(active)
	a.updateTray()
}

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
		NPMRegistryURL:   channelplugin.NPMRegistryURL(cfg.NPMRegistry),
		NPMRegistry:      cfg.NPMRegistry,
		RoomDefaultAgent: cfg.RoomDefaults.Settings().Agent,
		StateChange:      change, Preferences: cfg.UI, Language: mygo.App.Locale(), Production: !mygo.IsDev(),
		Extensions: extensions, MessageChannels: channels, ExtensionInstallation: a.r.extensions.SourceInstallation(),
		Providers: providers, ProvidersRevision: providersRevision,
		TrafficEnabled: a.r.extensions.Enabled(trafficID), Recording: a.recording, CaptureStarted: a.captureStarted,
		PinnedDomains: cfg.Traffic.PinnedDomains, Domains: a.r.interception.list(),
		Gateway: a.r.gateway.Status(), SavedAddress: a.r.connection.savedAddr, Addresses: addresses, Proxy: a.r.connection.status(),
		Certificate: a.certificate, CertificateError: errorText(a.certificateError),
	}, nil
}

func (d *Desktop) SetNPMRegistry(ctx context.Context, name string) error {
	return d.mutate(ctx, func() error { return config.SetNPMRegistry(d.app.r.home, name) })
}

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

func (d *Desktop) SetExtensionEnabled(ctx context.Context, id string, enabled bool) error {
	if !d.available() || d.app.pending.Load() {
		return errNotReady
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	set := func() error { return a.r.extensions.SetEnabled(id, enabled) }
	if a.r.extensions.IsChannel(id) {
		defer a.notifyState()
		return set()
	}
	return d.mutate(ctx, func() error {
		err := set()
		if err == nil && id == trafficID {
			a.applyRecording(a.recording)
		}
		return err
	})
}

func (d *Desktop) CancelExtensionEnable(ctx context.Context, id string) error {
	return d.readyVoid(func() error {
		d.app.r.extensions.CancelEnable(id)
		return nil
	})
}

func (d *Desktop) ChannelWebURL(ctx context.Context, id string) (string, error) {
	return withReadyCtx(d, ctx, func() (string, error) { return d.app.r.extensions.ChannelWebURL(ctx, id) })
}

func (d *Desktop) ResumeHTTPLogin(ctx context.Context, id string) error {
	return d.readyVoid(func() error {
		d.app.r.extensions.ResumeHTTPLogin(id)
		return nil
	})
}

func (d *Desktop) SyncProviderModels(ctx context.Context, id string) error {
	if !d.available() || d.app.pending.Load() {
		return errNotReady
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return d.app.r.providers.Sync(ctx, id)
}

func (d *Desktop) SaveProvider(ctx context.Context, in provider.Input) (string, error) {
	if !d.available() || d.app.pending.Load() {
		return "", errNotReady
	}
	defer d.app.notifyState()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return d.app.r.providers.Save(ctx, in)
}

func (d *Desktop) SetRecording(ctx context.Context, enabled bool) error {
	return d.mutate(ctx, func() error {
		if !d.app.r.extensions.Enabled(trafficID) {
			return errors.New("流量功能已关闭")
		}
		d.app.applyRecording(enabled)
		return nil
	})
}

func (d *Desktop) SetDomainPins(ctx context.Context, values []string) error {
	return d.mutate(ctx, func() error { return config.SetPinnedDomains(d.app.r.home, values) })
}
func (d *Desktop) SetListener(ctx context.Context, address string) error {
	return d.mutate(ctx, func() error {
		c := d.app.r.connection
		if err := c.checkListener(address); err != nil {
			return err
		}
		if err := config.SetGatewayAddress(c.home, address); err != nil {
			return err
		}
		c.savedAddr = address
		return nil
	})
}

func (d *Desktop) Restart(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	a.mu.Lock()
	defer a.mu.Unlock()
	if !d.available() || a.pending.Load() {
		return errNotReady
	}
	c := a.r.connection
	if err := c.checkListener(c.savedAddr); err != nil {
		return err
	}
	a.restart.Store(true)
	mygo.App.Quit()
	return nil
}

func (d *Desktop) SetDecryptionDomain(ctx context.Context, host string, enabled bool) error {
	return d.mutate(ctx, func() error { return d.app.r.interception.set(host, enabled) })
}
func (d *Desktop) SetProviderModels(ctx context.Context, id string, models []string) error {
	return d.mutate(ctx, func() error { return d.app.r.providers.SetEnabled(id, models) })
}
func (d *Desktop) DeleteProvider(ctx context.Context, id string) error {
	return d.mutate(ctx, func() error { return d.app.r.providers.Delete(id) })
}
func (d *Desktop) SetSystemProxy(ctx context.Context, enabled bool) error {
	return d.mutate(ctx, func() error { err := d.app.r.connection.set(enabled); d.app.updateTray(); return err })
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
func (d *Desktop) PostEventAccess(ctx context.Context, bundleID string, request bool) (bool, error) {
	return withReadyCtx(d, ctx, func() (bool, error) { return postEventAccess(bundleID, request) })
}
func (d *Desktop) OpenAccessibility(ctx context.Context) error {
	return d.readyVoid(openAccessibility)
}
func (d *Desktop) OpenFilesAndFolders(ctx context.Context) error {
	return d.readyVoid(openFilesAndFolders)
}
func (d *Desktop) InstallCertificate(ctx context.Context) error {
	return d.mutate(ctx, func() error {
		d.app.checkedAt = time.Time{}
		deadline, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return d.app.r.connection.install(deadline)
	})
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
func (d *Desktop) OpenLink(ctx context.Context, link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(link, "\\\r\n\t ") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return errors.New("链接地址不受支持")
	}
	return mygo.Shell.OpenExternal(link)
}

// CopyMCPToken keeps the credential out of renderer state and RPC results.
func (d *Desktop) CopyMCPToken(ctx context.Context) error {
	return d.readyVoid(func() error { return d.CopyText(ctx, d.app.r.mcpToken) })
}

func (d *Desktop) CopyText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return mygo.Clipboard.Write(transfer.TextData(text))
}
func (d *Desktop) ClearTraffic(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.app.r.traffic.Clear()
}
func (d *Desktop) Record(ctx context.Context, id traffic.ID) (traffic.Record, error) {
	return d.app.r.traffic.Get(ctx, id)
}
func (d *Desktop) Usage(ctx context.Context, period string) (usage.Report, error) {
	if err := ctx.Err(); err != nil {
		return usage.Report{}, err
	}
	sum, err := d.app.r.usage.Summary(period, time.Now())
	sum.Name(d.app.r.providers.Name)
	return sum, err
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
func (d *Desktop) ExportTraffic(ctx context.Context, ids []traffic.ID) error {
	return d.mutate(ctx, func() error {
		items := []traffic.Summary{}
		for _, id := range ids {
			if record, err := d.app.r.traffic.Get(ctx, id); err == nil {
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

func (d *Desktop) ListACPAgents(ctx context.Context) ([]channelplugin.ACPEntry, error) {
	return withReadyCtx(d, ctx, func() ([]channelplugin.ACPEntry, error) { return channelplugin.ACPRegistry(ctx) })
}
func (d *Desktop) InstallExtensionSource(ctx context.Context, request channelplugin.SourceRequest) (string, error) {
	return withReadyNotify(d, func() (string, error) { return d.app.r.extensions.InstallSource(ctx, request) })
}
func (d *Desktop) CancelExtensionSourceInstallation(ctx context.Context) error {
	return d.readyNotify(d.app.r.extensions.CancelSourceInstallation)
}
func (d *Desktop) MCPServices(ctx context.Context) ([]mcphub.MCPServiceState, error) {
	return withReadyCtx(d, ctx, d.app.r.mcpGateway.List)
}
func (d *Desktop) TestMCPService(ctx context.Context, in mcphub.MCPServiceInput) (result mcphub.MCPServiceProbe, err error) {
	err = d.mutate(ctx, func() error { result, err = d.app.r.mcpGateway.Probe(ctx, in); return err })
	return
}
func (d *Desktop) SaveMCPService(ctx context.Context, in mcphub.MCPServiceInput) error {
	return d.mutate(ctx, func() error { return d.app.r.mcpGateway.Save(ctx, in) })
}
func (d *Desktop) SetMCPServiceEnabled(ctx context.Context, name string, enabled bool) error {
	return d.mutate(ctx, func() error { return d.app.r.mcpGateway.SetEnabled(ctx, name, enabled) })
}
func (d *Desktop) DeleteMCPService(ctx context.Context, name string) error {
	return d.mutate(ctx, func() error { return d.app.r.mcpGateway.Delete(name) })
}
func (d *Desktop) ConfigureMessageChannel(ctx context.Context, id string, account messages.AccountConfig) (extension.HTTPRegistration, error) {
	return withReadyNotify(d, func() (extension.HTTPRegistration, error) {
		return d.app.r.extensions.ConfigureMessageChannel(ctx, id, account)
	})
}
func (d *Desktop) RegisterHTTPChannel(ctx context.Context, id, name, rawURL, password string) (extension.HTTPRegistration, error) {
	return withReadyNotify(d, func() (extension.HTTPRegistration, error) {
		return d.app.r.extensions.RegisterHTTPChannel(ctx, id, name, rawURL, password)
	})
}

func (d *Desktop) UpdateAccountTriggers(ctx context.Context, id, kind string, patch messages.RoomPatch) error {
	return d.readyNotify(func() error { return d.app.r.extensions.UpdateAccountTriggers(ctx, id, kind, patch) })
}

func (d *Desktop) ReadExtensionConfig(ctx context.Context, id string) (map[string]any, error) {
	return withReadyCtx(d, ctx, func() (map[string]any, error) { return d.app.r.extensions.ReadConfig(id) })
}
func (d *Desktop) InstallExtension(ctx context.Context, id string) error {
	return d.readyNotify(func() error { return d.app.r.extensions.Install(ctx, id) })
}
func (d *Desktop) LatestAgentVersion(ctx context.Context, id string) (string, error) {
	return withReadyCtx(d, ctx, func() (string, error) { return d.app.r.extensions.LatestAgentVersion(ctx, id) })
}
func (d *Desktop) UpdateExtension(ctx context.Context, id string) error {
	return d.readyNotify(func() error { return d.app.r.extensions.Update(ctx, id) })
}
func (d *Desktop) UninstallExtension(ctx context.Context, id string) error {
	return d.readyNotify(func() error { return d.app.r.extensions.Uninstall(ctx, id) })
}
func (d *Desktop) CancelExtensionInstallation(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.readyVoid(func() error { return d.app.r.extensions.CancelInstallation(id) })
}
func (d *Desktop) ListAgentModels(ctx context.Context, id string) ([]agent.Model, error) {
	return withReadyCtx(d, ctx, func() ([]agent.Model, error) { return d.app.r.messageRunner.ListModels(ctx, id, d.app.r.home) })
}

func (d *Desktop) ListRoomModels(ctx context.Context, id string) ([]agent.Model, error) {
	return withReadyCtx(d, ctx, func() ([]agent.Model, error) { return d.app.r.extensions.ListRoomModels(ctx, id) })
}
func (d *Desktop) SetDefaultAgent(ctx context.Context, id string) error {
	return d.readyNotify(func() error { return d.app.r.extensions.SetDefaultAgent(ctx, id) })
}
func (d *Desktop) SetAgentDefaultModel(ctx context.Context, id, model string) error {
	return d.readyNotify(func() error { return d.app.r.extensions.SetAgentDefaultModel(ctx, id, model) })
}

func (d *Desktop) SetACPSource(ctx context.Context, id string, gateway bool) error {
	return d.readyNotify(func() error { return d.app.r.extensions.SetACPSource(ctx, id, gateway) })
}

func (d *Desktop) ACPAccount(ctx context.Context, id, action, revision string) (agent.ACPAuth, error) {
	return withReadyNotify(d, func() (agent.ACPAuth, error) {
		return d.app.r.extensions.ACPAccount(ctx, id, action, revision)
	})
}

func (d *Desktop) AgentAccount(ctx context.Context, id, action string) error {
	return d.readyNotify(func() error {
		return d.app.r.extensions.AgentAccount(ctx, id, action, func(link string) error { return d.OpenLink(ctx, link) })
	})
}

func (d *Desktop) CancelAgentLogin(ctx context.Context, id string) error {
	return d.readyVoid(func() error { d.app.r.extensions.CancelAgentLogin(id); return nil })
}

func (d *Desktop) ListRooms(ctx context.Context) ([]messages.RoomSummary, error) {
	return withReady(d, func() ([]messages.RoomSummary, error) { return d.app.r.extensions.ListRooms(ctx) })
}
func (d *Desktop) ListRoomMessages(ctx context.Context, id string, limit int) ([]messages.Message, error) {
	return withReady(d, func() ([]messages.Message, error) { return messages.ReadRoomMessages(ctx, d.app.r.home, id, limit) })
}
func (d *Desktop) UpdateRoomSettings(ctx context.Context, id string, patch messages.RoomPatch) error {
	return d.readyVoid(func() error { return d.app.r.extensions.UpdateRoomSettings(ctx, id, patch) })
}
func (d *Desktop) ListSchedules(ctx context.Context) ([]scheduler.View, error) {
	return withReady(d, func() ([]scheduler.View, error) { return d.app.r.schedules.ListAll(ctx) })
}
func (d *Desktop) SetScheduleEnabled(ctx context.Context, roomID, id string, enabled bool) (scheduler.View, error) {
	return withReady(d, func() (scheduler.View, error) { return d.app.r.schedules.SetEnabled(ctx, roomID, id, enabled) })
}
func (d *Desktop) DeleteSchedule(ctx context.Context, roomID, id string) error {
	return d.readyVoid(func() error {
		_, err := d.app.r.schedules.Delete(ctx, scheduler.DeleteInput{RoomID: roomID, ID: id})
		return err
	})
}

func (d *Desktop) WorkScreen(ctx context.Context) (workscreen.WorkScreen, error) {
	return withReadyCtx(d, ctx, workscreen.Status)
}

func (d *Desktop) ChangeWorkScreen(ctx context.Context, operation, bundleID string) error {
	return d.mutate(ctx, func() error { return workscreen.Change(ctx, operation, bundleID) })
}
