package messages

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/favicon"
	"github.com/fishioon/aicat/internal/fileio"
)

type httpUser struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

type httpConnectResponse struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities"`
	Me           httpUser `json:"me"`
	Icon         string   `json:"icon,omitempty"`
}

type httpMessagesResponse struct {
	Cursor   string    `json:"cursor"`
	Messages []Message `json:"messages"`
}

type httpSendResponse struct {
	MsgID string `json:"msgid,omitempty"`
}

type httpRoomResponse struct {
	ID      string     `json:"id"`
	Type    string     `json:"type"`
	Name    string     `json:"name"`
	Avatar  string     `json:"avatar,omitempty"`
	Members []httpUser `json:"members,omitempty"`
}

type httpAPIError struct {
	Status  int
	Message string
	URL     string
}

func (e *httpAPIError) Error() string { return e.Message }

type httpSession struct {
	client *httpSourceClient
	source string
	selfID string
	info   httpConnectResponse
}

func (s *httpSession) has(cap string) bool {
	return s != nil && slices.Contains(s.info.Capabilities, cap)
}

type httpSourceClient struct {
	baseURL *url.URL
	token   string
	account string
	client  *http.Client
}

func newHTTPSourceClient(rawURL, token string) (*httpSourceClient, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("请填写有效的 HTTP 或 HTTPS 服务地址")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery, parsed.Fragment = "", ""
	return &httpSourceClient{baseURL: parsed, token: strings.TrimSpace(token), client: &http.Client{}}, nil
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
	body        io.Reader
	length      int64
}

func messagePayload(req SendRequest, roomDir string) (*httpPayload, func(), error) {
	var attachment json.RawMessage
	switch req.MsgType {
	case "file":
		attachment = req.File
	case "image":
		attachment = req.Image
	default:
		raw, err := json.Marshal(req)
		return &httpPayload{"application/json", bytes.NewReader(raw), int64(len(raw))}, func() {}, err
	}
	input, info, err := openRoomFile(roomDir, attachment, 32<<20)
	if err != nil {
		return nil, nil, err
	}
	req.File, req.Image = nil, nil
	meta, err := json.Marshal(req)
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err = w.WriteField("message", string(meta)); err == nil {
		_, err = w.CreateFormFile("attachment", info.Name())
	}
	offset := buf.Len()
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	body := io.MultiReader(bytes.NewReader(buf.Bytes()[:offset]), io.LimitReader(input, info.Size()), bytes.NewReader(buf.Bytes()[offset:]))
	return &httpPayload{w.FormDataContentType(), body, int64(buf.Len()) + info.Size()}, func() { input.Close() }, nil
}

func (c *httpSourceClient) do(ctx context.Context, timeout time.Duration, method, apiPath string, query url.Values, reqBody *httpPayload, accept string) (*http.Response, error) {
	var body io.Reader
	if reqBody != nil {
		body = reqBody.body
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(reqCtx, method, c.endpoint(apiPath, query), body)
	if err != nil {
		cancel()
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", reqBody.contentType)
		req.ContentLength = reqBody.length
	}
	if c.account != "" && apiPath != "/v1/connect" {
		req.Header.Set("X-Aicat-Account", url.PathEscape(c.account))
	}
	req.Header.Set("Accept", accept)
	resp, err := c.client.Do(req)
	if err != nil {
		cancel()
		return nil, err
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
		Error string `json:"error"`
		URL   string `json:"url"`
	}
	if json.Unmarshal(body, &parsed) == nil && (parsed.Error != "" || parsed.URL != "") {
		if parsed.Error == "" {
			parsed.Error = http.StatusText(status)
		}
		return &httpAPIError{Status: status, Message: parsed.Error, URL: parsed.URL}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, decodeAPIError(body, resp.StatusCode)
	}
	if dst != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, dst); err != nil {
			return resp.StatusCode, fmt.Errorf("无效响应 JSON: %w", err)
		}
	}
	return resp.StatusCode, nil
}

func (c *httpSourceClient) Connect(ctx context.Context) (httpConnectResponse, error) {
	var out httpConnectResponse
	_, err := c.doJSON(ctx, 15*time.Second, http.MethodPost, "/v1/connect", nil, nil, &out)
	if err != nil {
		return out, err
	}
	out.Me.ID = strings.TrimSpace(out.Me.ID)
	out.Name = strings.TrimSpace(out.Name)
	if !config.ValidChannelID(out.ID) || out.Me.ID == "" || strings.ContainsRune(out.Me.ID, 0) || out.Name == "" || out.Capabilities == nil {
		return out, errors.New("消息服务必须提供有效的 id、name、me.id 和 capabilities")
	}
	out.Icon = channelIcon(out.Icon)
	return out, nil
}

func (c *httpSourceClient) PollMessages(ctx context.Context, cursor string) (httpMessagesResponse, error) {
	var q url.Values
	if cursor != "" {
		q = url.Values{"cursor": {cursor}}
	}
	var out httpMessagesResponse
	_, err := c.doJSON(ctx, 45*time.Second, http.MethodGet, "/v1/messages", q, nil, &out)
	return out, err
}

func (c *httpSourceClient) SendMessage(ctx context.Context, req *httpPayload) (httpSendResponse, int, error) {
	var out httpSendResponse
	status, err := c.doJSON(ctx, 30*time.Second, http.MethodPost, "/v1/messages", nil, req, &out)
	return out, status, err
}

func (c *httpSourceClient) GetRoom(ctx context.Context, roomID string) (httpRoomResponse, error) {
	var out httpRoomResponse
	_, err := c.doJSON(ctx, 15*time.Second, http.MethodGet, "/v1/room", url.Values{"roomid": {roomID}}, nil, &out)
	return out, err
}

func (c *httpSourceClient) GetMedia(ctx context.Context, mediaID string, maxBytes int64) ([]byte, string, error) {
	resp, err := c.do(ctx, 60*time.Second, http.MethodGet, "/v1/media", url.Values{"media_id": {mediaID}}, nil, "*/*")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, "", decodeAPIError(body, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxBytes {
		return nil, "", channelhost.ErrInvalidAttachment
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

func NewHTTP(home, id string, runner *agent.Runner, changed, roomsChanged func()) *Channel {
	rooms := newRoomStore(home, id)
	c := &Channel{
		httpMode: true, home: home, id: id, runner: runner,
		changed: changed, roomsChanged: roomsChanged,
		rooms: rooms, inbox: &Inbox{rooms: rooms}, state: State{Phase: "stopped"},
	}
	raw, _ := os.ReadFile(c.httpIconPath())
	c.state.Icon = string(raw)
	return c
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

func (c *Channel) httpIconPath() string {
	return filepath.Join(c.home, "state", c.id, "channel-icon")
}

func (c *Channel) updateHTTPDisplay(name, icon string) {
	c.mu.Lock()
	changed := c.state.Icon != icon
	c.state.ServiceName, c.state.Icon = name, icon
	c.mu.Unlock()
	if changed {
		path := c.httpIconPath()
		if icon == "" {
			_ = os.Remove(path)
		} else if os.MkdirAll(filepath.Dir(path), 0700) == nil {
			_ = fileio.ReplaceCache(path, []byte(icon))
		}
	}
}

func (c *Channel) cursorPath(source string) string {
	return filepath.Join(c.home, "state", c.id, "cursor-"+digest([]byte(source))+".json")
}

func (c *Channel) loadCursor(source string) (string, error) {
	var state struct {
		Cursor string `json:"cursor"`
	}
	err := readRegularJSON(c.cursorPath(source), &state, "无效游标状态")
	if os.IsNotExist(err) {
		return "", nil
	}
	return state.Cursor, err
}

func (c *Channel) saveCursor(source, cursor string) error {
	return writeJSON(c.cursorPath(source), map[string]string{"cursor": cursor})
}

type HTTPBinding struct {
	Service   string `json:"service"`
	AccountID string `json:"accountId"`
	Source    string `json:"source"`
	Endpoint  string `json:"endpoint"`
	Token     string `json:"token"`
}

type HTTPHandshake struct {
	HTTPBinding
	Name, Icon string
	Login      *channelhost.Progress
}

func ConnectHTTP(ctx context.Context, endpoint, token string) (HTTPHandshake, error) {
	client, err := newHTTPSourceClient(endpoint, token)
	if err != nil {
		return HTTPHandshake{}, err
	}
	info, err := client.Connect(ctx)
	var failure *httpAPIError
	if errors.As(err, &failure) && failure.Status == http.StatusServiceUnavailable {
		return HTTPHandshake{Login: httpLoginProgress(failure.Message, client.resolveURL(failure.URL))}, nil
	}
	if err != nil {
		return HTTPHandshake{}, err
	}
	return HTTPHandshake{HTTPBinding: HTTPBinding{Service: info.ID, AccountID: info.Me.ID, Endpoint: client.baseURL.String(), Token: client.token}, Name: info.Name, Icon: info.Icon}, nil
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

func (c *Channel) awaitHTTPConnect(ctx context.Context, client *httpSourceClient) (httpConnectResponse, error) {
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
		info, err := client.Connect(ctx)
		var apiErr *httpAPIError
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

func (c *Channel) runHTTP(ctx context.Context, first func(activate func() error) error) error {
	ctx, stop := context.WithCancel(ctx)
	var dispatcher *Dispatcher
	defer func() {
		stop()
		if dispatcher != nil {
			dispatcher.Close()
		}
		c.mu.Lock()
		c.dispatcher, c.httpSession = nil, nil
		c.state.Phase, c.state.Progress = "stopped", nil
		c.mu.Unlock()
		c.changed()
	}()

	binding, err := c.HTTPBinding()
	if err != nil {
		return err
	}
	client, err := newHTTPSourceClient(binding.Endpoint, binding.Token)
	if err != nil {
		return err
	}
	for attempt := 0; ctx.Err() == nil; attempt++ {
		c.httpConnecting(nil)

		info, err := c.awaitHTTPConnect(ctx, client)
		if err == nil {
			err = c.checkHTTPIdentity(&binding, info)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.status("error", err.Error())
			if first != nil {
				return err
			}
			if !waitDuration(ctx, time.Duration(1<<min(attempt, 5))*time.Second) {
				return ctx.Err()
			}
			continue
		}

		source, selfID := binding.Source, binding.AccountID
		if client.account == "" {
			client.account = selfID
		}
		session := &httpSession{client: client, source: source, selfID: selfID, info: info}
		if dispatcher == nil {
			dispatcher = newDispatcher(ctx, c, source, selfID)
			c.mu.Lock()
			c.bindIdentity(source, selfID)
			c.dispatcher = dispatcher
			c.mu.Unlock()
			go dispatcher.Run()
		}
		c.mu.Lock()
		c.httpSession = session
		c.mu.Unlock()
		c.updateHTTPDisplay(info.Name, info.Icon)

		if first != nil {
			if err := first(func() error { return nil }); err != nil {
				return err
			}
			first = nil
		}
		c.status("connected", "")
		c.roomsChanged()
		attempt = 0

		err = c.pollHTTPLoop(ctx, session)
		c.mu.Lock()
		c.httpSession = nil
		c.mu.Unlock()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var apiErr *httpAPIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusServiceUnavailable {
				c.httpConnecting(httpLoginProgress(apiErr.Message, client.resolveURL(apiErr.URL)))
				continue
			}
			c.status("error", err.Error())
			if !waitDuration(ctx, time.Duration(1<<min(attempt, 5))*time.Second) {
				return ctx.Err()
			}
		}
	}
	return ctx.Err()
}

func (c *Channel) pollHTTPLoop(ctx context.Context, session *httpSession) error {
	cursor, err := c.loadCursor(session.source)
	if err != nil {
		return err
	}
	if cursor == "" && session.has("native_cursor") && filepath.IsLocal(session.selfID) && filepath.Base(session.selfID) == session.selfID {
		file := filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "cursor-"+session.selfID+".json")
		var saved struct {
			Cursor string `json:"cursor"`
		}
		if err := readRegularJSON(file, &saved, "无效的原生渠道游标"); err != nil && !os.IsNotExist(err) {
			return err
		}
		cursor = saved.Cursor
	}
	for ctx.Err() == nil {
		resp, err := session.client.PollMessages(ctx, cursor)
		if err != nil {
			return err
		}
		if resp.Cursor == "" || resp.Cursor == cursor {
			if len(resp.Messages) > 0 {
				return errors.New("HTTP 消息源返回了消息但未推进游标")
			}
			continue
		}
		if len(resp.Messages) > 0 {
			if session.has("rooms") {
				if err := c.refreshHTTPRooms(ctx, session, resp.Messages); err != nil {
					return err
				}
			}
			if _, err := c.receiveHTTPMessages(session.source, session.selfID, resp.Messages); err != nil {
				c.reportStorageError(err)
				if !waitDuration(ctx, 2*time.Second) {
					return ctx.Err()
				}
				continue
			}
			c.roomsChanged()
		}
		// The batch has already been dispatched. Retry only the cursor write.
		for {
			err := c.saveCursor(session.source, resp.Cursor)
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

func (c *Channel) httpConnecting(login *channelhost.Progress) {
	c.mu.Lock()
	phase, prev := c.state.Phase, c.state.Progress
	c.mu.Unlock()
	// Keep the login prompt visible while /v1/connect is in flight.
	if phase == "connecting" && (login == nil || (prev != nil && prev.Hint == login.Hint && prev.URL == login.URL)) {
		return
	}
	c.reportStatus("connecting", "", login)
}

func httpLoginProgress(hint, resolvedURL string) *channelhost.Progress {
	hint = strings.TrimSpace(hint)
	if resolvedURL != "" && !strings.Contains(hint, "{url}") {
		if hint == "" {
			hint = "[打开登录页面]({url})"
		} else {
			hint += "：[打开登录页面]({url})"
		}
	}
	return &channelhost.Progress{Steps: []string{"等待登录"}, Current: 0, Hint: hint, URL: resolvedURL}
}

func (c *Channel) receiveHTTPMessages(source, selfID string, msgs []Message) ([]Record, error) {
	roomKinds := make(map[string]string)
	prepared := make([]Message, len(msgs))
	for i, m := range msgs {
		m.Self = m.From == selfID
		if m.RoomType == "" && m.RoomID != "" {
			kind, ok := roomKinds[m.RoomID]
			if !ok {
				if pres, err := readPresentation(c.home, roomID(c.id, source, m.RoomID)); err == nil {
					kind = pres.Kind
				}
				roomKinds[m.RoomID] = kind
			}
			m.RoomType = kind
		}
		if m.RoomType == "group" && m.MentionStatus == "" {
			m.MentionStatus = "parsed"
		}
		prepared[i] = m
	}
	return c.receiveMessages(source, "", prepared, "")
}

func (c *Channel) refreshHTTPRooms(ctx context.Context, session *httpSession, msgs []Message) error {
	seen := make(map[string]bool)
	var updates []RoomPresentation
	for _, m := range msgs {
		if seen[m.RoomID] {
			continue
		}
		seen[m.RoomID] = true
		pres, err := readPresentation(c.home, roomID(c.id, session.source, m.RoomID))
		if err == nil && pres.RoomID != "" && (m.From == "" || pres.Members[m.From].Name != "") {
			continue
		}
		roomResp, err := session.client.GetRoom(ctx, m.RoomID)
		if err != nil {
			if m.RoomType == "" && pres.Kind == "" {
				return err
			}
			continue
		}
		if roomResp.ID != m.RoomID {
			return errors.New("消息服务返回了错误的会话 ID")
		}
		members := make(map[string]PersonPresentation, len(roomResp.Members))
		for _, member := range roomResp.Members {
			if member.ID != "" {
				members[member.ID] = PersonPresentation{Name: member.Name, Avatar: member.Avatar}
			}
		}
		updates = append(updates, RoomPresentation{
			RoomID: roomResp.ID, Name: roomResp.Name, Avatar: roomResp.Avatar, Kind: roomResp.Type, Members: members,
		})
	}
	if len(updates) > 0 {
		return c.inbox.savePresentations(session.source, updates)
	}
	return nil
}

func (c *Channel) sendHTTP(ctx context.Context, source string, req SendRequest) (Receipt, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	session, phase := c.httpSession, c.state.Phase
	c.mu.Unlock()
	if session == nil || phase != "connected" {
		return Receipt{}, errors.New("账号尚未连接")
	}
	if session.source != source {
		return Receipt{Delivery: Delivery{Status: "failed"}}, errors.New("发送绑定的 Room 或账号已发生变化")
	}
	if !session.has("send") {
		return Receipt{Delivery: Delivery{Status: "failed"}}, errors.New("这个渠道不支持外部发送")
	}
	body, closeBody, err := messagePayload(req, c.rooms.directory(session.source, req.RoomID))
	if err != nil {
		return Receipt{Delivery: Delivery{Status: "failed"}}, err
	}
	defer closeBody()
	receipt := Receipt{Delivery: Delivery{Source: "aicat-agent://mcp", ID: req.RequestID}}
	resp, status, err := session.client.SendMessage(ctx, body)
	if err != nil {
		var apiErr *httpAPIError
		if errors.As(err, &apiErr) {
			if apiErr.Status >= 400 && apiErr.Status < 500 {
				receipt.Status, receipt.Error = "failed", apiErr.Message
			} else {
				receipt.Status, receipt.Error = "unknown", apiErr.Message
			}
			return receipt, nil
		}
		receipt.Status, receipt.Error = "unknown", "发送结果不明，请勿重新发送"
		slog.Error("http message send failed", "channel", c.id, "request", req.RequestID, "error", err)
		return receipt, nil
	}
	if status != http.StatusOK {
		receipt.Status, receipt.Error = "unknown", "发送结果不明，请勿重新发送"
		return receipt, nil
	}
	receipt.Status = "sent"
	receipt.Result = &PlatformResult{MessageID: resp.MsgID, ChatID: req.RoomID, Channel: c.id, Confirmation: "http_200"}
	return receipt, nil
}

func (c *Channel) getHTTPMedia(ctx context.Context, room RoomIdentity, msgtype, mediaID, roomDir, refFile string) (RoomMedia, error) {
	c.mu.Lock()
	session := c.httpSession
	c.mu.Unlock()
	if session == nil || session.source != room.Source || !session.has("media") {
		return RoomMedia{Status: "unavailable"}, nil
	}
	maxBytes := int64(maxFileBytes)
	if msgtype == "image" {
		maxBytes = maxImageBytes
	}
	data, filename, err := session.client.GetMedia(ctx, mediaID, maxBytes)
	if err != nil {
		return RoomMedia{}, err
	}
	sum := md5.Sum(data)
	dir, err := os.MkdirTemp("", "aicat-http-media-")
	if err != nil {
		return RoomMedia{}, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, filename), data, 0600); err != nil {
		return RoomMedia{}, err
	}
	attachment, err := newImageAttachment(filename, filename, hex.EncodeToString(sum[:]))
	if err != nil {
		return RoomMedia{}, err
	}
	c.imageMu.Lock()
	defer c.imageMu.Unlock()
	if err := ctx.Err(); err != nil {
		return RoomMedia{}, err
	}
	if media, err := cachedRoomMedia(roomDir, refFile); err != nil || media.Status == "available" {
		return media, err
	}
	if err = attachment.storeWithLimit(dir, roomDir, maxBytes); err != nil {
		return RoomMedia{}, err
	}
	if err = writeJSON(refFile, map[string]string{"attachment_id": attachment.id}); err != nil {
		return RoomMedia{}, err
	}
	return availableRoomMedia(attachment.id), nil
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
