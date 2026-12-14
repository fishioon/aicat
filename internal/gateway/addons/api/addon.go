package api

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strconv"
	"strings"

	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

type Addon struct {
	proxy.BaseAddon
	authority string
	handler   http.Handler
}

func New(authority string, handler http.Handler) *Addon {
	return &Addon{authority: authority, handler: handler}
}

func (a *Addon) owns(authority string) bool {
	return requestmeta.IsLocalAuthority(authority) || strings.EqualFold(authority, a.authority) || strings.EqualFold(authority, listenaddr.ClientAddress(a.authority))
}

func (a *Addon) accessError(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	ip, parseErr := netip.ParseAddr(peer)
	if err != nil || parseErr != nil || !listenaddr.IsLocal(ip) {
		return "application endpoints are local only"
	}
	if !a.owns(r.Host) {
		return "unknown authority"
	}
	if r.Header.Get("Origin") != "" {
		return "browser origins are not allowed"
	}
	return ""
}

func (a *Addon) Requestheaders(flow *proxy.Flow) {
	if !a.owns(flow.Request.URL.Host) {
		return
	}
	req := flow.Request.Raw()
	requestmeta.MarkControl(req)
	flow.Stream = true
	if msg := a.accessError(req); msg != "" {
		h := http.Header{"Content-Type": {"text/plain; charset=utf-8"}, "Cache-Control": {"no-store"}, "X-Content-Type-Options": {"nosniff"}}
		flow.Response = &proxy.Response{StatusCode: http.StatusForbidden, Header: h, Body: []byte(msg + "\n")}
	}
}

func (a *Addon) AccessProxyServer(r *http.Request, w http.ResponseWriter) {
	if requestmeta.OriginHandled(r) || w.Header().Get("X-Aicat-Instance") != "" {
		return
	}
	if msg := a.accessError(r); msg != "" {
		http.Error(w, msg, http.StatusForbidden)
		return
	}
	a.handler.ServeHTTP(streaming(w), r)
}

type flushWriter struct {
	http.ResponseWriter
	flusher http.Flusher
}

func (w flushWriter) Flush() { w.flusher.Flush() }

func streaming(w http.ResponseWriter) http.ResponseWriter {
	if _, ok := w.(http.Flusher); ok {
		return w
	}
	v := reflect.ValueOf(w)
	if v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
		if field := v.Elem().FieldByName("ResponseWriter"); field.IsValid() && field.CanInterface() {
			if flusher, ok := field.Interface().(http.Flusher); ok {
				return flushWriter{w, flusher}
			}
		}
	}
	return w
}

func Handler(s *traffic.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/traffic", func(w http.ResponseWriter, r *http.Request) {
		limit, before := 200, uint64(0)
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 2000 {
				kit.WriteError(w, http.StatusBadRequest, "invalid limit (1..2000)")
				return
			}
			limit = n
		}
		if v := r.URL.Query().Get("before"); v != "" {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				kit.WriteError(w, http.StatusBadRequest, "invalid before ID")
				return
			}
			before = n
		}
		q := traffic.Query{Limit: limit, Before: traffic.ID(before), Host: r.URL.Query().Get("host"), Method: r.URL.Query().Get("method"), State: traffic.State(r.URL.Query().Get("state")), Text: r.URL.Query().Get("q")}
		page, err := s.List(r.Context(), q)
		writeResult(w, page, err)
	})
	mux.HandleFunc("GET /api/traffic/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
		if err != nil || id == 0 {
			kit.WriteError(w, http.StatusBadRequest, "invalid request ID")
			return
		}
		rec, err := s.Get(r.Context(), traffic.ID(id))
		writeResult(w, rec, err)
	})
	mux.HandleFunc("GET /api/bodies/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, err := s.OpenBody(r.Context(), traffic.BodyID(r.PathValue("id")))
		if err != nil {
			writeResult(w, nil, err)
			return
		}
		defer body.Reader.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Aicat-Body-State", body.Info.State)
		_, _ = io.Copy(w, body.Reader)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

func writeResult(w http.ResponseWriter, v any, err error) {
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, traffic.ErrNotFound) {
			status = http.StatusNotFound
		}
		kit.WriteError(w, status, err.Error())
		return
	}
	kit.WriteJSON(w, http.StatusOK, v)
}
