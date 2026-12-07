package mcphub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

var ErrReauthRequired = errors.New("OAuth authorization expired or required; please re-authorize")

var openBrowser = func(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "linux":
		cmd = exec.Command("xdg-open", rawURL)
	default:
		return fmt.Errorf("unsupported platform for browser login: %s", runtime.GOOS)
	}
	return cmd.Start()
}

type persistingTokenSource struct {
	mu       sync.Mutex
	base     oauth2.TokenSource
	state    *OAuthState
	onUpdate func(*OAuthState)
}

func newPersistingTokenSource(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token, onUpdate func(*OAuthState)) oauth2.TokenSource {
	state := &OAuthState{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     cfg.Endpoint.TokenURL,
		AuthURL:      cfg.Endpoint.AuthURL,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Expiry:       tok.Expiry,
		Scopes:       slices.Clone(cfg.Scopes),
	}
	if onUpdate != nil {
		onUpdate(state.clone())
	}
	return &persistingTokenSource{
		base:     cfg.TokenSource(ctx, tok),
		state:    state,
		onUpdate: onUpdate,
	}
}

func tokenSourceFromState(ctx context.Context, client *http.Client, state *OAuthState, onUpdate func(*OAuthState)) oauth2.TokenSource {
	if state == nil || (state.AccessToken == "" && state.RefreshToken == "") {
		return nil
	}
	tok := &oauth2.Token{
		AccessToken:  state.AccessToken,
		RefreshToken: state.RefreshToken,
		TokenType:    state.TokenType,
		Expiry:       state.Expiry,
	}
	if tok.TokenType == "" {
		tok.TokenType = "Bearer"
	}
	if state.TokenURL == "" || state.ClientID == "" || state.RefreshToken == "" {
		return oauth2.StaticTokenSource(tok)
	}
	cfg := &oauth2.Config{
		ClientID:     state.ClientID,
		ClientSecret: state.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:  state.AuthURL,
			TokenURL: state.TokenURL,
		},
		Scopes: slices.Clone(state.Scopes),
	}
	oauthCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	return &persistingTokenSource{
		base:     cfg.TokenSource(oauthCtx, tok),
		state:    state.clone(),
		onUpdate: onUpdate,
	}
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tok, err := p.base.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrReauthRequired, err)
	}
	changed := tok.AccessToken != p.state.AccessToken ||
		(tok.RefreshToken != "" && tok.RefreshToken != p.state.RefreshToken) ||
		!tok.Expiry.Equal(p.state.Expiry)
	if changed {
		p.state.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			p.state.RefreshToken = tok.RefreshToken
		}
		if tok.TokenType != "" {
			p.state.TokenType = tok.TokenType
		}
		p.state.Expiry = tok.Expiry
		if p.onUpdate != nil {
			p.onUpdate(p.state.clone())
		}
	}
	return tok, nil
}

type nonInteractiveOAuthHandler struct {
	source oauth2.TokenSource
}

func (h *nonInteractiveOAuthHandler) TokenSource(context.Context) (oauth2.TokenSource, error) {
	if h.source == nil {
		return nil, ErrReauthRequired
	}
	return h.source, nil
}

func (h *nonInteractiveOAuthHandler) Authorize(_ context.Context, _ *http.Request, resp *http.Response) error {
	if resp != nil && resp.Body != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	return ErrReauthRequired
}

func newInteractiveOAuthHandler(client *http.Client, initial *OAuthState, onUpdate func(*OAuthState)) (auth.OAuthHandler, func(), error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, fmt.Errorf("start OAuth callback server: %w", err)
	}
	redirectURL := fmt.Sprintf("http://%s/callback", listener.Addr().String())
	resultCh := make(chan *auth.AuthorizationResult, 1)
	errCh := make(chan error, 1)
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errCode := q.Get("error"); errCode != "" {
			desc := q.Get("error_description")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h3>Authorization failed</h3><p>You can close this tab and return to aicat.</p></body></html>")
			once.Do(func() {
				if desc != "" {
					errCh <- fmt.Errorf("OAuth authorization failed: %s (%s)", errCode, desc)
				} else {
					errCh <- fmt.Errorf("OAuth authorization failed: %s", errCode)
				}
			})
			return
		}
		code := q.Get("code")
		if code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h3>Missing authorization code</h3></body></html>")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><body><h3>Authorization complete</h3><p>You can close this tab and return to aicat.</p></body></html>")
		once.Do(func() {
			resultCh <- &auth.AuthorizationResult{
				Code:  code,
				State: q.Get("state"),
				Iss:   q.Get("iss"),
			}
		})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	cleanup := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
	var initialSource oauth2.TokenSource
	if initial != nil {
		initialSource = tokenSourceFromState(context.Background(), client, initial, onUpdate)
	}
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		RedirectURL: redirectURL,
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName:              "aicat",
				RedirectURIs:            []string{redirectURL},
				GrantTypes:              []string{"authorization_code", "refresh_token"},
				ResponseTypes:           []string{"code"},
				TokenEndpointAuthMethod: "none",
			},
		},
		RequestRefreshToken:   true,
		AcceptUnadvertisedIss: true,
		Client:                client,
		InitialTokenSource:    initialSource,
		NewTokenSource: func(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
			return newPersistingTokenSource(ctx, cfg, tok, onUpdate), nil
		},
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			if err := openBrowser(args.URL); err != nil {
				return nil, fmt.Errorf("open browser for OAuth login: %w", err)
			}
			select {
			case res := <-resultCh:
				return res, nil
			case err := <-errCh:
				return nil, err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return handler, cleanup, nil
}
