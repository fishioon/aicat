package codex

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"

	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/klauspost/compress/zstd"
)

const (
	Path    = "/backend-api/codex"
	Backend = "https://chatgpt.com"
	maxBody = 64 << 20
)

var (
	errTooLarge = errors.New("Codex 请求或解压后的请求超过 64 MiB 上限")
	openaiOnly  = [][]byte{
		[]byte(`"internal_chat_message_metadata_passthrough"`),
		[]byte(`"encrypted_function_args"`),
		[]byte(`"stream_options"`),
		[]byte(`"configuration_update"`),
	}
)

type Options struct {
	Backend   string
	Providers *provider.Store
	Forward   http.Handler
	Catalog   *Catalog
	Recorder  *traffic.Recorder
	Recording func() bool
}

type Handler struct {
	backend   *url.URL
	providers *provider.Store
	forward   http.Handler
	catalog   *Catalog
	recorder  *traffic.Recorder
	recording func() bool
	transport *http.Transport
	client    *http.Client
}

func New(o Options) (*Handler, error) {
	backend, err := url.Parse(cmp.Or(o.Backend, Backend))
	if err != nil || backend.Host == "" || backend.Scheme != "https" && backend.Scheme != "http" {
		return nil, errors.New("codex: backend must be an absolute HTTP(S) origin")
	}
	transport := kit.DirectTransport()
	return &Handler{
		backend: backend, providers: o.Providers, forward: o.Forward, catalog: o.Catalog,
		recorder: o.Recorder, recording: o.Recording, transport: transport,
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (h *Handler) Takes(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, Path+"/") {
		return false
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, Path), "/")
	switch {
	case webSocket(r.Header), r.Method == http.MethodGet && rest == "/models":
		return true
	case r.Method == http.MethodPost && (rest == "/responses" || rest == "/responses/compact"):
		_, body, err := readBody(r)
		return err == nil && strings.Contains(modelOf(body), "/")
	}
	return false
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, Path), "/")
	if webSocket(r.Header) {
		writeError(w, http.StatusUpgradeRequired, "aicat serves Codex over plain HTTP")
		return
	}
	switch {
	case r.Method == http.MethodGet && rest == "/models":
		h.models(w, r)
		return
	case r.Method == http.MethodPost && (rest == "/responses" || rest == "/responses/compact"):
		_, body, err := readBody(r)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errTooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			writeError(w, status, err.Error())
			return
		}
		if model := modelOf(body); strings.Contains(model, "/") {
			h.vendor(w, r, rest, body, model)
			return
		}
	}
	h.passthrough(w, r)
}

func (h *Handler) vendor(w http.ResponseWriter, r *http.Request, rest string, body []byte, model string) {
	id, name, _ := strings.Cut(model, "/")
	if rest == "/responses/compact" || compacting(body) {
		writeError(w, http.StatusBadRequest, "aicat 暂不支持压缩供应商模型的对话（"+model+"）。请新开一个对话，或换回 ChatGPT 自带的模型。")
		return
	}
	models := h.providers.ResponsesModels()
	idx := slices.IndexFunc(models, func(m provider.ResponsesModel) bool { return m.Provider == id && m.ID == name })
	if idx < 0 {
		writeError(w, http.StatusBadRequest, "模型 "+model+" 不可用：供应商未在 aicat 中保存，或模型不在已同步的列表里、没有启用。请在 aicat 的“接入供应商”中重新同步或勾选这个模型。")
		return
	}
	if !models[idx].OpenAI {
		body = forVendor(body)
	}
	out, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://aicat/v1/responses", bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusBadGateway, "无法构造供应商请求")
		return
	}
	out.Header.Set("Content-Type", "application/json")
	if accept := r.Header.Get("Accept"); accept != "" {
		out.Header.Set("Accept", accept)
	}
	out.Header.Set("User-Agent", "aicat")
	out.Header.Set(usage.AgentHeader, "Codex")
	h.forward.ServeHTTP(w, out)
}

func (h *Handler) models(w http.ResponseWriter, r *http.Request) {
	target := *h.backend
	target.Path, target.RawQuery = r.URL.Path, r.URL.RawQuery
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for key, values := range r.Header {
		if !hop(key) && http.CanonicalHeaderKey(key) != "Host" {
			req.Header[key] = append([]string(nil), values...)
		}
	}
	for _, key := range []string{"Accept-Encoding", "If-None-Match", "If-Modified-Since"} {
		req.Header.Del(key)
	}
	rec := h.mirror(req)
	rec.RequestBody(nil)
	res, err := h.client.Do(req)
	if err != nil {
		rec.Finish(traffic.Failed, err.Error())
		writeError(w, http.StatusBadGateway, "无法从 "+h.backend.Host+" 获取 Codex 模型列表："+err.Error())
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		h.relay(w, res, rec)
		return
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20+1))
	if err != nil || len(body) > 16<<20 {
		rec.Finish(traffic.Failed, "model list unreadable or too large")
		writeError(w, http.StatusBadGateway, "Codex 模型列表读取失败或过大")
		return
	}
	var document map[string]json.RawMessage
	var own []json.RawMessage
	if json.Unmarshal(body, &document) != nil || json.Unmarshal(document["models"], &own) != nil {
		rec.Finish(traffic.Failed, "not a model list")
		writeError(w, http.StatusBadGateway, "Codex 模型列表格式无效")
		return
	}
	seen := map[string]bool{}
	for _, raw := range own {
		var item struct {
			Slug string `json:"slug"`
		}
		_ = json.Unmarshal(raw, &item)
		seen[item.Slug] = true
	}
	for _, e := range h.entries(len(own)+100, false) {
		if !seen[e.Slug] {
			b, _ := marshal(e)
			own = append(own, b)
		}
	}
	if own == nil {
		own = []json.RawMessage{}
	}
	document["models"], _ = marshal(own)
	merged, _ := marshal(document)
	header := res.Header.Clone()
	for _, key := range strings.Split(header.Get("Connection"), ",") {
		header.Del(strings.TrimSpace(key))
	}
	for key := range header {
		if hop(key) {
			header.Del(key)
		}
	}
	for _, key := range []string{"Content-Length", "Content-Encoding", "Content-Md5", "Digest", "Last-Modified", "Set-Cookie"} {
		header.Del(key)
	}
	header.Set("Content-Type", "application/json")
	header.Set("Cache-Control", "no-cache")
	header.Set("ETag", withTag(res.Header.Get("ETag"), h.tag()))
	h.retag(header)
	h.relay(w, &http.Response{StatusCode: res.StatusCode, Proto: res.Proto, Header: header, Body: io.NopCloser(bytes.NewReader(merged))}, rec)
}

func (h *Handler) passthrough(w http.ResponseWriter, r *http.Request) {
	target := *h.backend
	target.Path, target.RawPath, target.RawQuery = r.URL.Path, r.URL.RawPath, r.URL.RawQuery
	header := r.Header.Clone()
	header.Del("Accept-Encoding")
	rec := h.mirror(&http.Request{Method: r.Method, URL: &target, Proto: r.Proto, Header: header})
	r.Body = rec.RequestBody(r.Body)
	(&httputil.ReverseProxy{
		Transport:     h.transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL, pr.Out.Host = &target, target.Host
			pr.Out.Header.Del("Accept-Encoding")
		},
		ModifyResponse: func(res *http.Response) error {
			h.retag(res.Header)
			res.Body = rec.Response(res)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			rec.Finish(traffic.Failed, err.Error())
			writeError(w, http.StatusBadGateway, "无法连接 "+h.backend.Host+"："+err.Error())
		},
	}).ServeHTTP(w, r)
}

func (h *Handler) retag(header http.Header) {
	if v := header.Get("X-Models-Etag"); v != "" && !strings.Contains(v, tagMark) {
		header.Set("X-Models-Etag", withTag(v, h.tag()))
	}
}

func (h *Handler) relay(w http.ResponseWriter, res *http.Response, rec *traffic.Mirror) {
	body := rec.Response(res)
	defer body.Close()
	for key, values := range res.Header {
		if !hop(key) {
			w.Header()[key] = values
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, body)
}

func (h *Handler) mirror(r *http.Request) *traffic.Mirror {
	if h.recorder == nil || h.recording != nil && !h.recording() {
		return nil
	}
	header := r.Header.Clone()
	for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
		if header.Get(name) != "" {
			header.Set(name, "[aicat]")
		}
	}
	return h.recorder.Mirror(traffic.Request{Method: r.Method, URL: r.URL.String(), Proto: r.Proto, Header: header})
}

func hop(key string) bool {
	switch http.CanonicalHeaderKey(key) {
	case "Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade":
		return true
	}
	return false
}

func webSocket(header http.Header) bool {
	return strings.EqualFold(header.Get("Upgrade"), "websocket")
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Cache-Control", "no-store")
	kit.WriteJSON(w, status, map[string]any{"error": map[string]string{"type": "aicat_error", "message": message}})
}

func readBody(r *http.Request) (raw, decoded []byte, err error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil, nil
	}
	raw, err = io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body.Close()
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	if err != nil {
		return raw, nil, errors.New("读取 Codex 请求失败")
	}
	if len(raw) > maxBody {
		return raw, nil, errTooLarge
	}
	var reader io.Reader
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) {
	case "", "identity":
		return raw, raw, nil
	case "gzip":
		z, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return raw, nil, errors.New("无效的 gzip 请求")
		}
		defer z.Close()
		reader = z
	case "zstd":
		z, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderMaxMemory(128<<20), zstd.WithDecoderConcurrency(1))
		if err != nil {
			return raw, nil, errors.New("无效的 zstd 请求")
		}
		defer z.Close()
		reader = z
	default:
		return raw, nil, errors.New("不支持的 Codex Content-Encoding")
	}
	decoded, err = io.ReadAll(io.LimitReader(reader, maxBody+1))
	if err != nil {
		return raw, nil, errors.New("解压 Codex 请求失败")
	}
	if len(decoded) > maxBody {
		return raw, nil, errTooLarge
	}
	return raw, decoded, nil
}

func modelOf(body []byte) string {
	var q struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &q)
	return q.Model
}

func compacting(body []byte) bool {
	var q struct {
		Input []struct {
			Type string `json:"type"`
		} `json:"input"`
	}
	return json.Unmarshal(body, &q) == nil && slices.ContainsFunc(q.Input, func(it struct {
		Type string `json:"type"`
	}) bool {
		return it.Type == "compaction_trigger"
	})
}

func forVendor(body []byte) []byte {
	if !slices.ContainsFunc(openaiOnly, func(k []byte) bool { return bytes.Contains(body, k) }) {
		return body
	}
	var q map[string]json.RawMessage
	if json.Unmarshal(body, &q) != nil {
		return body
	}
	changed := false
	var so map[string]json.RawMessage
	if json.Unmarshal(q["stream_options"], &so) == nil {
		if _, ok := so["reasoning_summary_delivery"]; ok {
			changed = true
			delete(so, "reasoning_summary_delivery")
			if q["stream_options"], _ = marshal(so); len(so) == 0 {
				delete(q, "stream_options")
			}
		}
	}
	var items []json.RawMessage
	if json.Unmarshal(q["input"], &items) == nil {
		out, dropped := items[:0], false
		for _, raw := range items {
			var it map[string]json.RawMessage
			if json.Unmarshal(raw, &it) != nil {
				out = append(out, raw)
				continue
			}
			if string(it["type"]) == `"configuration_update"` {
				dropped = true
				continue
			}
			_, meta := it["internal_chat_message_metadata_passthrough"]
			_, sealed := it["encrypted_function_args"]
			if meta || sealed {
				dropped = true
				delete(it, "internal_chat_message_metadata_passthrough")
				delete(it, "encrypted_function_args")
				raw, _ = marshal(it)
			}
			out = append(out, raw)
		}
		if dropped {
			changed = true
			q["input"], _ = marshal(out)
		}
	}
	if !changed {
		return body
	}
	if b, err := marshal(q); err == nil {
		return b
	}
	return body
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
