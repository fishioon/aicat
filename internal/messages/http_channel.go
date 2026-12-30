package messages

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/favicon"
	layout "github.com/fishioon/aicat/internal/home"
)

const roomPresentationTTL = 10 * time.Minute

type httpConnectRequest struct {
	AccountID     string         `json:"account_id,omitempty"`
	Probe         bool           `json:"probe,omitempty"`
	FixedUsername string         `json:"username,omitempty"`
	Password      string         `json:"password,omitempty"`
	Config        map[string]any `json:"config,omitempty"`
}

type httpConnectResponse struct {
	URL            string   `json:"url,omitempty"`
	ChannelID      string   `json:"channel_id"`
	Username       string   `json:"username"`
	AccountName    string   `json:"account_name,omitempty"`
	OrganizationID string   `json:"organization_id,omitempty"`
	Name           string   `json:"name"`
	Token          string   `json:"token"`
	Capabilities   []string `json:"capabilities"`
	AccountID      string   `json:"account_id"`
	Icon           string   `json:"icon,omitempty"`
}

type messagePage struct {
	Cursor   string            `json:"cursor"`
	Messages []json.RawMessage `json:"messages"`
}

func (p messagePage) decode(channel string) []Message {
	messages := make([]Message, 0, len(p.Messages))
	for i, raw := range p.Messages {
		var msg Message
		var err error
		if len(raw) > MaxMessageBytes {
			err = errors.New("消息超过大小限制")
		} else if err = json.Unmarshal(raw, &msg); err != nil {
			if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && e.Field != "" {
				err = fmt.Errorf("消息字段 %s 类型错误", e.Field)
			} else {
				err = errors.New("消息格式错误")
			}
		} else {
			err = msg.validateExternal()
		}
		if err != nil {
			slog.Warn("skipping invalid channel message", "channel", channel, "index", i, "error", err)
			continue
		}
		messages = append(messages, msg)
	}
	return messages
}

type httpSendResponse struct {
	MsgID string `json:"msgid,omitempty"`
}

type httpUploadMediaResponse struct {
	MediaID string `json:"media_id"`
}

type httpAPIError struct {
	ActiveAccountID string
	Status          int
	Message         string
	URL             string
	RetryAfter      time.Duration
}

func (e *httpAPIError) Error() string { return e.Message }

type httpSession struct {
	client *httpSourceClient

	selfID    string
	info      httpConnectResponse
	rooms     map[string]sessionRoom
	rulesFile os.FileInfo
	rules     map[string]messageRules
}

func (s *httpSession) has(cap string) bool {
	return s != nil && slices.Contains(s.info.Capabilities, cap)
}

type httpSourceClient struct {
	baseURL      *url.URL
	connectToken string
	sessionToken string
	invalidate   func(error)
	session      context.Context
	client       *http.Client
}

func newHTTPSourceClient(rawURL, connectToken string) (*httpSourceClient, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("请填写有效的 HTTP 或 HTTPS 服务地址")
	}
	host := parsed.Hostname()
	if parsed.Scheme == "http" && !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("远程消息渠道必须使用 HTTPS")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery, parsed.Fragment = "", ""
	return &httpSourceClient{baseURL: parsed, connectToken: strings.TrimSpace(connectToken), client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *httpSourceClient) endpoint(path string, query url.Values) string {
	u := *c.baseURL
	u.Path = strings.TrimRight(c.baseURL.Path, "/") + path
	if query != nil {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func (c *httpSourceClient) resolveURL(raw string) string {
	ref, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return ""
	}
	resolved := c.baseURL.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

type httpPayload struct {
	contentType string
	filename    string
	body        io.Reader
	length      int64
}

func jsonPayload(v any) (*httpPayload, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &httpPayload{contentType: "application/json", body: bytes.NewReader(raw), length: int64(len(raw))}, nil
}

func (c *httpSourceClient) do(ctx context.Context, timeout time.Duration, method, apiPath string, query url.Values, reqBody *httpPayload, accept string) (*http.Response, error) {
	var body io.Reader
	if reqBody != nil {
		body = reqBody.body
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	if c.session != nil {
		if err := c.session.Err(); err != nil {
			cancel()
			return nil, err
		}
		stop := context.AfterFunc(c.session, cancel)
		closeRequest := cancel
		cancel = func() { stop(); closeRequest() }
	}
	req, err := http.NewRequestWithContext(reqCtx, method, c.endpoint(apiPath, query), body)
	if err != nil {
		cancel()
		return nil, err
	}
	authToken := c.sessionToken
	if apiPath == "/v1/connect" {
		authToken = c.connectToken
	}
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", reqBody.contentType)
		req.ContentLength = reqBody.length
		if reqBody.filename != "" {
			req.Header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": reqBody.filename}))
		}
	}
	req.Header.Set("Accept", accept)
	resp, err := c.client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	if (resp.StatusCode == 401 || resp.StatusCode == 409) && c.invalidate != nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		cancel()
		failure := decodeAPIError(body, resp.StatusCode)
		c.invalidate(failure)
		return nil, failure
	}
	resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

func decodeAPIError(body []byte, status int) *httpAPIError {
	var parsed struct {
		ActiveAccountID string `json:"active_account_id"`
		Error           string `json:"error"`
		URL             string `json:"url"`
	}
	if json.Unmarshal(body, &parsed) == nil && (parsed.Error != "" || parsed.URL != "") {
		if parsed.Error == "" {
			parsed.Error = http.StatusText(status)
		}
		return &httpAPIError{Status: status, Message: parsed.Error, URL: parsed.URL, ActiveAccountID: parsed.ActiveAccountID}
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
	}
	return &httpAPIError{Status: status, Message: msg}
}

func (c *httpSourceClient) doJSON(ctx context.Context, timeout time.Duration, method, apiPath string, query url.Values, reqBody *httpPayload, dst any) (int, error) {
	resp, err := c.do(ctx, timeout, method, apiPath, query, reqBody, "application/json")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	limit := int64(4 << 20)
	if _, ok := dst.(*messagePage); ok {
		limit = 16 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(body)) > limit {
		return resp.StatusCode, errors.New("消息服务响应超过大小限制")
	}
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := decodeAPIError(body, resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests {
			if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
				e.RetryAfter = time.Duration(secs) * time.Second
			} else if until, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil {
				e.RetryAfter = time.Until(until)
			}
		}
		return resp.StatusCode, e
	}
	if dst != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, dst); err != nil {
			return resp.StatusCode, fmt.Errorf("无效响应 JSON: %w", err)
		}
	}
	return resp.StatusCode, nil
}

func (c *httpSourceClient) Connect(ctx context.Context, req httpConnectRequest) (httpConnectResponse, error) {
	payload, err := jsonPayload(req)
	if err != nil {
		return httpConnectResponse{}, err
	}
	var out httpConnectResponse
	_, err = c.doJSON(ctx, 35*time.Second, http.MethodPost, "/v1/connect", nil, payload, &out)
	if err != nil {
		return out, err
	}

	out.Name = strings.TrimSpace(out.Name)
	out.Token = strings.TrimSpace(out.Token)
	out.Username = strings.TrimSpace(out.Username)
	if out.Username == req.FixedUsername {
		out.Username = ""
	}
	if !config.ValidChannelID(out.ChannelID) ||
		out.Token == "" || !config.ValidAccountID(out.AccountID) || out.AccountID == InternalFrom || out.Name == "" || out.Capabilities == nil {
		return out, errors.New("消息服务必须提供有效的 channel_id、name、token、account_id 和 capabilities")
	}
	out.Icon = channelIcon(out.Icon)
	if !strings.HasPrefix(out.URL, "/") || out.URL == "/" || out.URL == "/v1/connect" ||
		path.Clean(out.URL) != out.URL || strings.ContainsAny(out.URL, "\\%?# \r\n\t") {
		out.URL = ""
	}
	c.sessionToken = out.Token
	return out, nil
}

func (c *Channel) WebURL(ctx context.Context) (string, error) {
	c.mu.Lock()
	session := c.httpSession
	available := c.connectedLocked() && session.info.URL != ""
	c.mu.Unlock()
	if !available {
		return "", errors.New("当前渠道无法打开网页")
	}
	var result struct {
		URL string `json:"url"`
	}
	client := session.client
	_, err := client.doJSON(ctx, 10*time.Second, http.MethodPost, session.info.URL, nil, nil, &result)
	if err != nil {
		return "", errors.New("获取网页链接失败，请稍后重试")
	}
	target, err := url.Parse(result.URL)
	if err != nil || result.URL == "" || strings.ContainsAny(result.URL, "\\ \r\n\t") || target.User != nil {
		return "", errors.New("链接地址不受支持")
	}
	target = client.baseURL.ResolveReference(target)
	if (!c.managed && (target.Scheme != client.baseURL.Scheme || target.Host != client.baseURL.Host)) ||
		target.Hostname() == "" || (target.Scheme != "https" && !(target.Scheme == "http" && (target.Hostname() == "127.0.0.1" || target.Hostname() == "::1"))) {
		return "", errors.New("链接地址不受支持")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connectedLocked() || c.httpSession != session {
		return "", errors.New("当前渠道无法打开网页")
	}
	return target.String(), nil
}

func (c *httpSourceClient) PollMessages(ctx context.Context, cursor string) (messagePage, error) {
	var q url.Values
	if cursor != "" {
		q = url.Values{"cursor": {cursor}}
	}
	var out messagePage
	_, err := c.doJSON(ctx, 45*time.Second, http.MethodGet, "/v1/messages", q, nil, &out)
	return out, err
}

func (c *httpSourceClient) prepareMedia(ctx context.Context, roomDir, relPath string, local bool) (string, error) {
	input, info, err := openRoomFile(roomDir, relPath, 32<<20)
	if err != nil {
		return "", err
	}
	defer input.Close()
	if local {
		absolute, err := filepath.Abs(input.Name())
		if err != nil {
			return "", err
		}
		path := filepath.ToSlash(absolute)
		if strings.HasPrefix(path, "//") {
			return "", ErrInvalidAttachment
		}
		return (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(path, "/")}).String(), nil
	}
	contentType := mime.TypeByExtension(filepath.Ext(info.Name()))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	payload := &httpPayload{
		contentType: contentType,
		filename:    info.Name(),
		body:        io.LimitReader(input, info.Size()),
		length:      info.Size(),
	}
	var out httpUploadMediaResponse
	if _, err := c.doJSON(ctx, 60*time.Second, http.MethodPost, "/v1/media", nil, payload, &out); err != nil {
		return "", err
	}
	out.MediaID = strings.TrimSpace(out.MediaID)
	if out.MediaID == "" {
		return "", errors.New("消息服务未返回有效的 media_id")
	}
	return out.MediaID, nil
}

func (c *httpSourceClient) SendMessage(ctx context.Context, req SendRequest) Receipt {
	receipt := Receipt{ID: req.RequestID}
	payload, err := jsonPayload(req)
	if err != nil {
		receipt.Status, receipt.Error = "failed", err.Error()
		return receipt
	}
	var out httpSendResponse
	status, err := c.doJSON(ctx, 30*time.Second, http.MethodPost, "/v1/messages", nil, payload, &out)
	if err == nil && status == http.StatusOK {
		receipt.Status, receipt.MsgID = "sent", out.MsgID
		return receipt
	}
	receipt.Status, receipt.Error = "unknown", "发送结果不明，请勿重新发送"
	if apiErr, ok := errors.AsType[*httpAPIError](err); ok {
		receipt.Error = apiErr.Message
		if apiErr.Status >= 400 && apiErr.Status < 500 {
			receipt.Status = "failed"
		}
	}
	return receipt
}

func (c *httpSourceClient) GetRoom(ctx context.Context, roomID string) (Room, error) {
	var out Room
	_, err := c.doJSON(ctx, 15*time.Second, http.MethodGet, "/v1/room", url.Values{"roomid": {roomID}}, nil, &out)
	return out, err
}

func (c *httpSourceClient) GetMedia(ctx context.Context, mediaID, output string) ([]byte, string, error) {
	query := url.Values{"media_id": {mediaID}}
	if output != "" {
		query.Set("output_dir", output)
		var result struct{ Filename string }
		_, err := c.doJSON(ctx, 60*time.Second, http.MethodGet, "/v1/media", query, nil, &result)
		return nil, result.Filename, err
	}
	resp, err := c.do(ctx, 60*time.Second, http.MethodGet, "/v1/media", query, nil, "*/*")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, "", decodeAPIError(body, resp.StatusCode)
	}
	maxBytes := int64(maxFileBytes)
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		maxBytes = maxImageBytes
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", ErrInvalidAttachment
	}
	return data, parseDownloadFilename(resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Type")), nil
}

func parseDownloadFilename(disposition, contentType string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil {
		if name := filepath.Base(strings.TrimSpace(params["filename"])); validAttachmentName(name) {
			return name
		}
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		if exts, err := mime.ExtensionsByType(mediaType); err == nil && len(exts) > 0 {
			return "media" + exts[0]
		}
	}
	return "media"
}

func channelIcon(data string) string {
	header, encoded, _ := strings.Cut(data, ",")
	switch header {
	case "data:image/png;base64", "data:image/jpeg;base64", "data:image/webp;base64":
		icon := favicon.Read(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
		if icon != nil && header == "data:"+http.DetectContentType(icon)+";base64" {
			return icon.DataURL()
		}
	}
	return ""
}

func (c *Channel) updateHTTPDisplay(name, icon string) {
	c.mu.Lock()
	changed := c.state.Icon != icon
	c.state.ServiceName, c.state.Icon = name, icon
	c.mu.Unlock()
	if changed {
		if db, err := openRoomDB(c.home); err == nil {
			_, _ = db.sql.Exec("UPDATE channel_accounts SET icon=? WHERE channel_id=? AND account_id=?", icon, c.id, c.AccountID())
		}
	}
}

func (c *Channel) loadCursor() (string, error) {
	db, err := openRoomDB(c.home)
	if err != nil {
		return "", err
	}
	var cursor string
	err = db.sql.QueryRow("SELECT cursor FROM channel_cursors WHERE channel_id=? AND account_id=? AND source=?", c.id, c.AccountID(), c.Account.CursorSource()).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return cursor, err
}

func (c *Channel) saveCursor(cursor string) error {
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	_, err = db.sql.Exec("INSERT INTO channel_cursors(channel_id,account_id,source,cursor) VALUES(?,?,?,?) ON CONFLICT(channel_id,account_id,source) DO UPDATE SET cursor=excluded.cursor", c.id, c.AccountID(), c.Account.CursorSource(), cursor)
	return err
}

type HTTPHandshake struct {
	httpConnectResponse
	Endpoint string
	Login    *Progress
}

func ConnectHTTP(ctx context.Context, endpoint, password string) (HTTPHandshake, error) {
	client, err := newHTTPSourceClient(endpoint, "")
	if err != nil {
		return HTTPHandshake{}, err
	}
	info, err := client.Connect(ctx, httpConnectRequest{Password: password})
	var failure *httpAPIError
	if errors.As(err, &failure) && failure.Status == http.StatusServiceUnavailable {
		return HTTPHandshake{Login: httpLoginProgress(failure.Message, client.resolveURL(failure.URL))}, nil
	}
	if err != nil {
		return HTTPHandshake{}, err
	}
	return HTTPHandshake{httpConnectResponse: info, Endpoint: client.baseURL.String()}, nil
}

func httpLoginInterval(elapsed time.Duration) time.Duration {
	switch {
	case elapsed < time.Minute:
		return 2 * time.Second
	case elapsed < 2*time.Minute:
		return 5 * time.Second
	case elapsed < 3*time.Minute:
		return 10 * time.Second
	case elapsed < 5*time.Minute:
		return 30 * time.Second
	default:
		return time.Minute
	}
}

func (c *Channel) ResumeHTTPLogin() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.httpLoginWake == nil || c.state.Progress == nil || c.state.Progress.URL == "" {
		return
	}
	select {
	case c.httpLoginWake <- struct{}{}:
	default:
	}
}

func (c *Channel) awaitHTTPConnect(ctx context.Context, client *httpSourceClient, req httpConnectRequest, activate func() error) (httpConnectResponse, error) {
	wake := make(chan struct{}, 1)
	c.mu.Lock()
	c.httpLoginWake = wake
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.httpLoginWake = nil
		c.mu.Unlock()
	}()

	started := time.Now()
	for {
		info, err := c.proc.connect(ctx, client, req)
		if c.accountConflict(err, "ACCOUNT_INACTIVE") {
			if err := activate(); err != nil {
				return httpConnectResponse{}, err
			}
			c.standby()
			if err := c.proc.waitAccount(ctx, c.AccountID()); err != nil {
				return httpConnectResponse{}, err
			}
			started = time.Now()
			continue
		}
		var apiErr *httpAPIError
		if errors.As(err, &apiErr) && apiErr.Status == 429 && waitDuration(ctx, max(time.Second, apiErr.RetryAfter)) {
			continue
		}
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
			return info, err
		}
		c.httpConnecting(httpLoginProgress(apiErr.Message, client.resolveURL(apiErr.URL)))
		select {
		case <-ctx.Done():
			return httpConnectResponse{}, ctx.Err()
		case <-wake:
			started = time.Now()
		case <-time.After(httpLoginInterval(time.Since(started))):
		}
	}
}

func (c *Channel) startManaged(ctx context.Context, cfg map[string]any) (*managedProcess, httpConnectRequest, error) {
	plugin, err := channelplugin.New(c.home).Resolve(c.Account.PluginID)
	if err != nil || plugin.Manifest == nil {
		return nil, httpConnectRequest{}, errors.New("请先安装渠道插件")
	}
	m := plugin.Manifest
	if err = c.validatePluginSettings(*m, cfg); err != nil {
		return nil, httpConnectRequest{}, err
	}
	password, _ := cfg["password"].(string)

	delete(cfg, "password")
	c.mu.Lock()
	c.manifest = m
	c.mu.Unlock()
	roomsDir, err := filepath.Abs(layout.Rooms(c.home))
	if err != nil {
		return nil, httpConnectRequest{}, err
	}
	extra := map[string]string{"AICAT_ROOMS_DIR": roomsDir, "AICAT_ACCOUNT_ID": c.AccountID()}
	addNativeTestContext(extra)
	req := httpConnectRequest{FixedUsername: m.FixedUsername, Password: password, Config: cfg}
	if m.SharedProcess {
		req.AccountID = c.AccountID()
	}
	proc, err := c.Processes.start(ctx, filepath.Join(layout.Channels(c.home), c.Account.PluginID), plugin, extra)
	return proc, req, err
}

func (c *Channel) accountConflict(err error, code string) bool {
	e, ok := errors.AsType[*httpAPIError](err)
	return c.managed && c.AccountID() != "" && ok && e.Status == http.StatusConflict && e.Message == code
}

func (c *Channel) Run(ctx context.Context, first func() error) error {
	ctx, stop := context.WithCancel(ctx)
	var dispatcher *Dispatcher
	defer func() {
		stop()
		c.mu.Lock()
		c.dispatcher = nil
		c.mu.Unlock()
		if dispatcher != nil {
			dispatcher.wg.Wait()
		}
		c.mu.Lock()
		proc := c.proc
		c.httpSession, c.proc = nil, nil
		c.state.PID, c.state.Phase, c.state.Progress = 0, "stopped", nil
		c.mu.Unlock()
		if proc != nil {
			proc.Close()
		}
		c.changed()
	}()

	credentials, err := c.credentials()
	if err != nil {
		return err
	}

	activate := func() error {
		if first == nil {
			return nil
		}
		if err := first(); err != nil {
			return err
		}
		first = nil
		return nil
	}
	var connectReq httpConnectRequest
	for attempt := 0; ctx.Err() == nil; attempt++ {
		c.httpConnecting(nil)

		var (
			client   *httpSourceClient
			proc     *managedProcess
			procDone <-chan struct{}
			err      error
		)
		if c.managed {
			proc = c.proc
			if proc == nil {
				var settings map[string]any
				settings, err = c.settings()
				if err == nil {
					proc, connectReq, err = c.startManaged(ctx, settings)
				}
			}
			if err == nil {
				client, err = newHTTPSourceClient(proc.Endpoint, proc.Token)
			}
			if proc != nil {
				procDone = proc.Done()
				c.mu.Lock()
				c.proc, c.state.PID = proc, proc.PID()
				c.mu.Unlock()
			}
		} else {
			client, err = newHTTPSourceClient(c.Account.Endpoint, "")
			connectReq = httpConnectRequest{Password: credentials.Secret}
		}

		var info httpConnectResponse
		if err == nil {
			info, err = c.awaitHTTPConnect(ctx, client, connectReq, activate)
		}
		if err == nil {
			err = c.checkIdentity(info)
		}
		if err != nil {
			if proc != nil {
				proc.Close()
				c.mu.Lock()
				c.proc, c.state.PID = nil, 0
				c.mu.Unlock()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.status("error", err.Error())
			if first != nil {
				return err
			}
			if c.accountConflict(err, "ACCOUNT_REENABLE_REQUIRED") {
				<-ctx.Done()
				return ctx.Err()
			}
			if !waitHTTPRetry(ctx, attempt, err) {
				return ctx.Err()
			}
			continue
		}

		selfID := info.AccountID
		session := &httpSession{client: client, selfID: selfID, info: info}
		if dispatcher == nil {
			dispatcher = newDispatcher(ctx, c, selfID)
			c.mu.Lock()
			c.dispatcher = dispatcher
			c.mu.Unlock()
		}
		pollCtx, pollCancel := context.WithCancelCause(ctx)
		client.session = pollCtx
		client.invalidate = func(reason error) {
			c.mu.Lock()
			if c.httpSession == session {
				c.httpSession = nil
			}
			c.mu.Unlock()
			pollCancel(reason)
		}
		c.mu.Lock()
		c.httpSession = session
		c.mu.Unlock()
		c.updateHTTPDisplay(info.Name, info.Icon)

		if err := activate(); err != nil {
			pollCancel(nil)
			return err
		}
		c.status("connected", "")
		c.roomsChanged()
		attempt = 0

		if procDone != nil {
			go func() {
				select {
				case <-procDone:
					pollCancel(nil)
				case <-pollCtx.Done():
				}
			}()
		}
		err = c.pollHTTPLoop(pollCtx, session)
		invalidated := pollCtx.Err() != nil
		if cause := context.Cause(pollCtx); c.accountConflict(cause, "ACCOUNT_INACTIVE") || c.accountConflict(cause, "ACCOUNT_REENABLE_REQUIRED") {
			err = cause
		}
		pollCancel(nil)

		c.mu.Lock()
		c.httpSession = nil
		keep := proc != nil && proc.group != nil && c.accountConflict(err, "ACCOUNT_INACTIVE")
		if proc != nil && !keep {
			c.proc, c.state.PID = nil, 0
		}
		c.mu.Unlock()
		if keep {
			proc.releaseSession()
		} else if proc != nil {
			proc.Close()
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c.accountConflict(err, "ACCOUNT_INACTIVE") {
				continue
			}
			if c.accountConflict(err, "ACCOUNT_REENABLE_REQUIRED") {
				c.status("error", err.Error())
				<-ctx.Done()
				return ctx.Err()
			}
			var apiErr *httpAPIError
			if invalidated && proc == nil && waitDuration(ctx, time.Second) {
				continue
			}
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusServiceUnavailable {
				c.httpConnecting(httpLoginProgress(apiErr.Message, client.resolveURL(apiErr.URL)))
				continue
			}
			c.status("error", err.Error())
			if !waitHTTPRetry(ctx, attempt, err) {
				return ctx.Err()
			}
		}
	}
	return ctx.Err()
}

func (c *Channel) pollHTTPLoop(ctx context.Context, session *httpSession) error {
	cursor, err := c.loadCursor()
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		resp, err := session.client.PollMessages(ctx, cursor)
		if err != nil {
			var apiErr *httpAPIError
			if errors.As(err, &apiErr) && apiErr.Status == 429 && waitDuration(ctx, max(time.Second, apiErr.RetryAfter)) {
				continue
			}
			return err
		}
		if resp.Messages == nil {
			return errors.New("消息服务必须返回 messages 数组")
		}
		if resp.Cursor == "" || resp.Cursor == cursor {
			if len(resp.Messages) > 0 {
				return errors.New("HTTP 消息源返回了消息但未推进游标")
			}
			continue
		}
		msgs := resp.decode(c.id)
		if len(msgs) > 0 {
			if err := c.receiveMessages(ctx, session, msgs); err != nil {
				return err
			}
			c.roomsChanged()
		}
		for {
			err := c.saveCursor(resp.Cursor)
			c.reportStorageError(err)
			if err == nil {
				break
			}
			if !waitDuration(ctx, 2*time.Second) {
				return ctx.Err()
			}
		}
		cursor = resp.Cursor
	}
	return ctx.Err()
}

func (c *Channel) standby() {
	c.mu.Lock()
	waiting := c.state.Phase == "standby"
	c.mu.Unlock()
	if !waiting {
		c.status("standby", "")
	}
}

func (c *Channel) httpConnecting(login *Progress) {
	c.mu.Lock()
	phase, prev := c.state.Phase, c.state.Progress
	c.mu.Unlock()
	if phase == "connecting" && (login == nil || (prev != nil && prev.Hint == login.Hint && prev.URL == login.URL)) {
		return
	}
	c.reportStatus("connecting", "", login)
}

func httpLoginProgress(hint, resolvedURL string) *Progress {
	hint = strings.TrimSpace(hint)
	if resolvedURL != "" && !strings.Contains(hint, "{url}") {
		if hint == "" {
			hint = "[打开登录页面]({url})"
		} else {
			hint += "：[打开登录页面]({url})"
		}
	}
	return &Progress{Steps: []string{"等待登录"}, Current: 0, Hint: hint, URL: resolvedURL}
}

// Retain only IDs of named senders active since the last profile refresh.
type sessionRoom struct {
	id      string
	expires time.Time
	senders []string
}

func (r *sessionRoom) known(msgs []Message, profile Room) bool {
	all := true
	for i := range msgs {
		from := msgs[i].From
		if from == "" || slices.Contains(r.senders, from) {
			continue
		}
		if member, ok := profile.Member(from); ok && member.Name != "" {
			r.senders = append(r.senders, from)
		} else {
			all = false
		}
	}
	return all
}

func (c *Channel) refreshHTTPRooms(ctx context.Context, s *httpSession, groups map[string][]Message) error {
	if !s.has("rooms") {
		return nil
	}
	now := time.Now()
	for key, msgs := range groups {
		cached := s.rooms[key]
		fresh := now.Before(cached.expires)
		if fresh && cached.known(msgs, Room{}) {
			continue
		}
		db, err := openRoomDB(c.home)
		if err != nil {
			return err
		}
		if fresh {
			var raw string
			if err = db.sql.QueryRow("SELECT members_json FROM rooms WHERE room_id=?", cached.id).Scan(&raw); err != nil {
				return err
			}
			var profile Room
			profile.Members = decodeMembersJSON(raw)
			if cached.known(msgs, profile) {
				s.rooms[key] = cached
				continue
			}
		}
		r, err := s.client.GetRoom(ctx, key)
		if err != nil {
			var apiErr *httpAPIError
			if errors.As(err, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 409 || apiErr.Status == 429) {
				return err
			}
			if cached.id == "" {
				id, kind, lookupErr := db.roomID(c.id, s.selfID, key)
				if lookupErr != nil || kind == "" {
					return err
				}
				s.rooms[key] = sessionRoom{id: id}
			}
			continue
		}
		if r.ID != key {
			return errors.New("消息服务返回了错误的会话 ID")
		}
		if err = r.validate(); err != nil {
			return err
		}
		id, err := db.saveRoom(c.id, s.selfID, r)
		if err != nil {
			return err
		}
		current := sessionRoom{id: id, expires: now.Add(roomPresentationTTL)}
		current.known(msgs, r)
		s.rooms[key] = current
	}
	return nil
}

func waitDuration(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func waitHTTPRetry(ctx context.Context, attempt int, err error) bool {
	delay := time.Duration(1<<min(attempt, 5)) * time.Second
	if retry, ok := errors.AsType[*httpAPIError](err); ok {
		delay = max(delay, retry.RetryAfter)
	}
	return waitDuration(ctx, delay)
}
