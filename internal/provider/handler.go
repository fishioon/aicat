package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
)

const (
	Path    = "/v1/"
	masked  = "[aicat]"
	maxBody = 64 << 20
)

var (
	ErrAccountUnavailable = errors.New("该账号模型未共享、未启用或不支持此接口")
	credentialHeaders     = []string{"Authorization", "X-Api-Key", "Api-Key", "Proxy-Authorization"}
	direct                = kit.DirectTransport()
)

// Accounts exposes only explicitly shared models. Credentials stay inside the extension.
type Accounts interface {
	SharedModels(api string) []ChatModel
	RequestShared(context.Context, string, string, string, map[string]json.RawMessage) (*http.Response, error)
}

type Handler struct {
	Accounts  Accounts
	store     *Store
	recorder  *traffic.Recorder
	recording func() bool
	usage     *usage.Store
	transport http.RoundTripper
}

func NewHandler(store *Store, recorder *traffic.Recorder, recording func() bool, calls *usage.Store) *Handler {
	return &Handler{store: store, recorder: recorder, recording: recording, usage: calls, transport: direct}
}

func apiOf(path string) string {
	switch {
	case path == "/v1/messages" || strings.HasPrefix(path, "/v1/messages/"):
		return "anthropic"
	case path == "/v1/chat/completions":
		return "chat"
	case path == "/v1/responses" || strings.HasPrefix(path, "/v1/responses/"):
		return "responses"
	}
	return ""
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	agent := usage.AgentOf(r.Header)
	r.Header.Del(usage.AgentHeader)
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		h.models(w)
		return
	}
	api := apiOf(r.URL.Path)
	if api == "" || r.Method != http.MethodPost {
		writeError(w, http.StatusNotFound, "aicat 按请求里的 model 选择供应商，只提供 /v1/messages、/v1/chat/completions、/v1/responses 和 /v1/models")
		return
	}
	if enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc != "" && enc != "identity" {
		writeError(w, http.StatusUnsupportedMediaType, "aicat 读不了压缩的请求正文（Content-Encoding: "+enc+"）")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body.Close()
	if err != nil || len(body) > maxBody {
		writeError(w, http.StatusRequestEntityTooLarge, "读取请求失败，或请求超过 64 MiB 上限")
		return
	}
	var q map[string]json.RawMessage
	var model string
	if json.Unmarshal(body, &q) != nil || json.Unmarshal(q["model"], &model) != nil && q["model"] != nil {
		writeError(w, http.StatusBadRequest, "请求不是有效的 JSON")
		return
	}
	// Account IDs use a reserved namespace. Never infer a subscription from
	// a bare slug or fall back to an API key when sharing has been revoked.
	if strings.HasPrefix(model, "@") {
		id, name, ok := strings.Cut(model, "/")
		if !ok || name == "" || h.Accounts == nil || (r.URL.Path != "/v1/responses" && r.URL.Path != "/v1/chat/completions" && r.URL.Path != "/v1/messages") {
			writeError(w, 400, "账号模型或接口不可用")
			return
		}
		res, err := h.Accounts.RequestShared(r.Context(), id, name, api, q)
		meter := h.usage.Begin(usage.Record{Agent: agent, Provider: id, Model: name, API: api}, start)
		if err != nil {
			meter.Fail(err)
			code := http.StatusBadGateway
			if errors.Is(err, ErrAccountUnavailable) {
				code = http.StatusForbidden
			}
			writeError(w, code, err.Error())
			return
		}
		body := meter.Response(res)
		defer body.Close()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(res.StatusCode)
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			buf := make([]byte, 32<<10)
			for {
				n, err := body.Read(buf)
				if n > 0 {
					if _, e := w.Write(buf[:n]); e != nil {
						return
					}
					_ = http.NewResponseController(w).Flush()
				}
				if err != nil {
					return
				}
			}
		}
		_, _ = io.Copy(w, body)
		return
	}
	e, name, err := h.store.resolve(model)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if counted := api == "chat" && askUsage(q); name != model || counted {
		q["model"], _ = json.Marshal(name)
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(q); err != nil {
			writeError(w, http.StatusBadRequest, "请求不是有效的 JSON")
			return
		}
		body = bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.Header.Del("Content-Length")
	meter := h.usage.Begin(usage.Record{Agent: agent, Provider: e.ID, Model: name, API: api}, start)
	h.forward(w, r, e, strings.TrimPrefix(r.URL.Path, "/v1"), meter)
}

func askUsage(q map[string]json.RawMessage) bool {
	var stream bool
	if json.Unmarshal(q["stream"], &stream) != nil || !stream {
		return false
	}
	var options map[string]json.RawMessage
	if raw, ok := q["stream_options"]; ok && json.Unmarshal(raw, &options) != nil {
		return false
	}
	if options == nil {
		options = map[string]json.RawMessage{}
	}
	if _, set := options["include_usage"]; set {
		return false
	}
	options["include_usage"] = json.RawMessage("true")
	q["stream_options"], _ = json.Marshal(options)
	return true
}

func (h *Handler) models(w http.ResponseWriter) {
	type row struct {
		ID          string `json:"id"`
		Object      string `json:"object"`
		Type        string `json:"type"`
		DisplayName string `json:"display_name"`
		OwnedBy     string `json:"owned_by"`
		Created     int    `json:"created"`
		CreatedAt   string `json:"created_at"`
	}
	list := struct {
		Object  string `json:"object"`
		Data    []row  `json:"data"`
		HasMore bool   `json:"has_more"`
		FirstID string `json:"first_id,omitempty"`
		LastID  string `json:"last_id,omitempty"`
	}{Object: "list", Data: []row{}}
	catalog := h.store.catalog()
	if h.Accounts != nil {
		for _, m := range h.Accounts.SharedModels("") {
			catalog = append(catalog, listed{ID: m.Provider + "/" + m.ID, Name: m.Name, Provider: m.Provider})
		}
	}
	for _, m := range catalog {
		list.Data = append(list.Data, row{ID: m.ID, Object: "model", Type: "model", DisplayName: m.Name, OwnedBy: m.Provider, CreatedAt: "1970-01-01T00:00:00Z"})
	}
	if n := len(list.Data); n > 0 {
		list.FirstID, list.LastID = list.Data[0].ID, list.Data[n-1].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	kit.WriteJSON(w, http.StatusOK, list)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Cache-Control", "no-store")
	kit.WriteJSON(w, status, map[string]any{"type": "error", "error": map[string]string{"type": "invalid_request_error", "message": "aicat: " + message}})
}

func (h *Handler) forward(w http.ResponseWriter, r *http.Request, e entry, rest string, meter *usage.Meter) {
	target, err := url.Parse(e.BaseURL + rest)
	if err != nil {
		meter.Fail(err)
		writeError(w, http.StatusBadGateway, "供应商的接口地址无效")
		return
	}
	target.RawQuery = r.URL.RawQuery
	rec := h.begin(r, target)
	r.Body = rec.RequestBody(r.Body)
	(&httputil.ReverseProxy{
		Transport:     h.transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL, pr.Out.Host = target, target.Host
			for _, name := range credentialHeaders {
				pr.Out.Header.Del(name)
			}
			pr.Out.Header.Del("Accept-Encoding")
			switch {
			case e.Key == "":
			case apiOf(r.URL.Path) == "anthropic":
				pr.Out.Header.Set("X-Api-Key", e.Key)
			default:
				pr.Out.Header.Set("Authorization", "Bearer "+e.Key)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			res.Body = rec.Response(res)
			res.Body = meter.Response(res)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			meter.Fail(err)
			state := traffic.Failed
			if errors.Is(err, context.Canceled) {
				state = traffic.Canceled
			}
			rec.Finish(state, err.Error())
			http.Error(w, "aicat: "+err.Error(), http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
}

func (h *Handler) begin(r *http.Request, target *url.URL) *traffic.Mirror {
	if h.recorder == nil || h.recording != nil && !h.recording() {
		return nil
	}
	header := r.Header.Clone()
	for _, name := range credentialHeaders {
		if header.Get(name) != "" {
			header.Set(name, masked)
		}
	}
	return h.recorder.Mirror(traffic.Request{Method: r.Method, URL: target.String(), Proto: r.Proto, Header: header})
}
