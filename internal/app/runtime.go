package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/gateway"
	"github.com/fishioon/aicat/internal/gateway/addons/api"
	"github.com/fishioon/aicat/internal/gateway/addons/publicfiles"
	capture "github.com/fishioon/aicat/internal/gateway/addons/traffic"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/mcphub"
	"github.com/fishioon/aicat/internal/mcpserver"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/scheduler"
	"github.com/fishioon/aicat/internal/systemproxy"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
	"github.com/sirupsen/logrus"
)

const trafficID = "traffic"

type Options struct {
	Home, Addr string
	Intercept  []string
}

type runtime struct {
	closeLog           func()
	traffic            *traffic.Service
	gateway            *gateway.Gateway
	capture            *capture.Addon
	cancel             context.CancelFunc
	done               chan struct{}
	err                error
	home               string
	interception       *interception
	initialRecording   bool
	initialPreferences config.Preferences
	connection         *connection
	providers          *provider.Store
	usage              *usage.Store
	extensions         *extension.Host
	messageRunner      *agent.Runner
	schedules          *scheduler.Service
	mcpGateway         *mcphub.Gateway
	mcpToken           string
	background         sync.WaitGroup
}

func openRuntimeLog(home string) (func(), error) {
	dir := layout.Logs(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "aicat.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	prevSlog, prevLogrus := slog.Default(), logrus.StandardLogger().Out
	out := io.MultiWriter(os.Stderr, file)
	logrus.SetOutput(out)
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	return func() { slog.SetDefault(prevSlog); logrus.SetOutput(prevLogrus); _ = file.Close() }, nil
}

func builtinExtensions() []*extension.Item {
	return []*extension.Item{
		{Extension: extension.Extension{ID: trafficID, Name: "流量", Summary: "检查经过网关的 HTTP 和 HTTPS 请求与响应", Lede: "检查经过网关的 HTTP 和 HTTPS 请求与响应。", Categories: []string{"网络", "调试"}}},
	}
}

func start(ctx context.Context, o Options) (result *runtime, startErr error) {
	if err := layout.Check(o.Home); err != nil {
		return nil, err
	}
	closeLog, err := openRuntimeLog(o.Home)
	if err != nil {
		return nil, err
	}
	defer func() {
		if startErr != nil {
			slog.Error("aicat startup failed", "err", startErr)
			closeLog()
		}
	}()
	cfg, err := config.Load(o.Home)
	if err != nil {
		return nil, err
	}
	if err := initCommandPath(defaultCommandPaths()); err != nil {
		return nil, err
	}
	if o.Addr != "" {
		cfg.Gateway.Addr = o.Addr
	}
	if o.Intercept != nil {
		cfg.Gateway.InterceptHosts = o.Intercept
	}
	var publishing *publicfiles.Addon
	if settings := cfg.Gateway.Public; settings != nil {
		if publishing, err = publicfiles.New(settings.Directory); err != nil {
			return nil, err
		}
	}
	credentials := layout.Credentials(o.Home)
	if err = os.MkdirAll(credentials, 0700); err != nil {
		return nil, err
	}
	if err = os.Chmod(credentials, 0700); err != nil {
		return nil, err
	}
	ca, err := certificate.Open(layout.CA(o.Home))
	if err != nil {
		return nil, err
	}
	service, err := traffic.New(cfg.TrafficOptions())
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var calls *usage.Store
	var messageRunner *agent.Runner
	var extensions *extension.Host
	defer func() {
		if startErr != nil {
			cancel()
			if messageRunner != nil {
				messageRunner.Close()
			}
			if extensions != nil {
				extensions.Close()
			}
			service.Close()
			if calls != nil {
				calls.Close()
			}
		}
	}()
	addon := capture.New(service.Recorder())
	endpoints := http.NewServeMux()
	providers, err := provider.Open(o.Home)
	if err != nil {
		return nil, err
	}
	calls, err = usage.Open(o.Home)
	if err != nil {
		return nil, err
	}
	syncPrices := func() {
		sources, revision := providers.PriceSources()
		calls.SetSources(cfg.Pricing, sources, revision)
	}
	providers.OnChange(syncPrices)
	syncPrices()
	models := provider.NewHandler(providers, service.Recorder(), addon.Recording, calls)
	endpoints.Handle(provider.Path, models)
	endpoints.Handle(usage.Path, usage.Handler(calls, providers.Name))
	token, err := mcpserver.Token(o.Home)
	if err != nil {
		return nil, err
	}
	clientAddr := listenaddr.ClientAddress(cfg.Gateway.Addr)
	roomTokens := mcpserver.NewRoomTokens()
	mcpGateway := mcphub.New(o.Home)
	agents := &gateway.AgentProxy{
		CA: ca, GatewayAddr: clientAddr,
		Calls: calls, Recorder: service.Recorder(), Recording: addon.Recording,
	}
	messageRunner = extension.NewAgentRunner(agent.Options{
		AgentNetwork: agents.Environment,
		SSHConfig: func(room, token string) (string, []string, error) {
			return mcpGateway.SSHConfig(clientAddr, room, token)
		},
		Runtime: agent.Runtime{
			Home:         o.Home,
			ModelBaseURL: "http://" + clientAddr + "/v1",
			Providers:    providers,
			MCPURL:       "http://" + clientAddr + "/mcp",
			MCPTokenFile: layout.MCPToken(o.Home),
		},
		IssueRoomToken: roomTokens.Issue,
		Public:         cfg.Gateway.Public,
	})
	mcpGateway.SetRoomHeaders(mcpserver.RoomHeadersFromContext)
	extensions, err = extension.New(runCtx, o.Home, messageRunner, builtinExtensions())
	if err != nil {
		return nil, err
	}
	extensions.MountRooms(endpoints)
	mcpGateway.PresentURL = mcpserver.PrivatePresenter(extensions)
	schedules, err := scheduler.Open(o.Home, extensions.ScheduledRoomExists, extensions.DeliverScheduled)
	if err != nil {
		return nil, err
	}
	tools, toolsErr := mcpserver.New(runCtx, o.Home, token, service, extensions, providers, schedules, roomTokens, cfg.Prompts, mcpGateway.Instructions, mcpGateway.Attach)
	if toolsErr != nil {
		slog.Warn("MCP unavailable", "err", toolsErr)
		tools = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "MCP credentials unavailable", http.StatusServiceUnavailable)
		})
	}
	endpoints.Handle("/mcp", tools)
	endpoints.Handle("/", api.Handler(service))
	policy := newInterception(o.Home, cfg.Gateway.InterceptHosts)
	var addons []proxy.Addon
	if publishing != nil {
		addons = append(addons, publishing)
	}
	gw, err := gateway.New(gateway.Options{
		Agents:        agents,
		HandleConnect: mcpGateway.HandleConnect(roomTokens.ProxyHeaders),
		Addons:        append(addons, api.New(cfg.Gateway.Addr, endpoints), addon),
		Addr:          cfg.Gateway.Addr, CA: ca, BufferedBodyLimit: cfg.Gateway.BufferedBodyLimit,
		ShouldIntercept: func(req *http.Request) bool {
			return ca.Available() && policy.shouldIntercept(req)
		},
	})
	if err != nil {
		return nil, err
	}
	r := &runtime{
		closeLog: closeLog, traffic: service, gateway: gw, capture: addon, cancel: cancel, done: make(chan struct{}),
		home: o.Home, interception: policy, initialRecording: cfg.Traffic.Recording, initialPreferences: cfg.UI,
		providers: providers, usage: calls, extensions: extensions, messageRunner: messageRunner, schedules: schedules, mcpGateway: mcpGateway, mcpToken: token,
		connection: &connection{proxy: systemproxy.New(o.Home), home: o.Home, addr: cfg.Gateway.Addr, savedAddr: cfg.Gateway.Addr, authority: ca, disconnect: gw.ResetConnections, desired: cfg.SystemProxy.Enabled},
	}
	go func() {
		r.err = gw.Run(runCtx)
		if e := r.connection.prepareQuit(); e != nil {
			slog.Error("restore system proxy failed", "err", e)
		}
		close(r.done)
	}()
	select {
	case <-gw.Ready():
		mcpGateway.Start(runCtx)
		for id, section := range cfg.Extensions {
			if section.Enabled {
				_ = extensions.Set(id, true)
			}
		}
		addon.SetRecording(extensions.Enabled(trafficID) && cfg.Traffic.Recording)
		r.background.Go(func() {
			<-runCtx.Done()
			mcpGateway.Stop()
		})
		r.background.Go(func() { schedules.Run(runCtx) })
		r.background.Go(func() { calls.RefreshPrices(runCtx, o.Home) })
		slog.Info("aicat ready at", "addr", cfg.Gateway.Addr, "ca", ca.PublicPath(), "interceptHosts", cfg.Gateway.InterceptHosts)
		return r, nil
	case <-r.done:
		return nil, r.err
	case <-ctx.Done():
		cancel()
		<-r.done
		return nil, errors.Join(ctx.Err(), r.err)
	}
}

func (r *runtime) close() error {
	defer r.closeLog()
	restoreErr := r.connection.prepareQuit()
	r.cancel()
	// Stop background model requests before waiting for the gateway to drain.
	r.messageRunner.Close()
	<-r.done
	r.background.Wait()
	r.extensions.Close()
	err := r.err
	drained := make(chan struct{})
	go func() { r.capture.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(time.Second):
		err = errors.Join(err, errors.New("traffic capture did not drain"))
	}
	return errors.Join(restoreErr, err, r.traffic.Close(), r.usage.Close())
}

func Serve(ctx context.Context, o Options) error {
	r, err := start(ctx, o)
	if err != nil {
		return err
	}
	r.connection.startup()
	select {
	case <-ctx.Done():
	case <-r.done:
	}
	return r.close()
}
