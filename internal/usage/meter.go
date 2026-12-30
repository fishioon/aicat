package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxEvent = 1 << 20
	maxJSON  = 8 << 20
)

type Meter struct {
	store    *Store
	rec      Record
	start    time.Time
	once     sync.Once
	stream   bool
	line     []byte
	dropLine bool
	body     []byte
	whole    bool
}

func (s *Store) Begin(rec Record, start time.Time) *Meter {
	if s == nil {
		return nil
	}
	rec.At = start
	return &Meter{store: s, rec: rec, start: start}
}

func (m *Meter) Response(res *http.Response) io.ReadCloser {
	if m == nil {
		return res.Body
	}
	m.rec.Status = res.StatusCode
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	m.stream = media == "text/event-stream"
	m.whole = true
	return &meterBody{ReadCloser: res.Body, m: m}
}

func (m *Meter) Fail(err error) {
	if m == nil {
		return
	}
	m.rec.Error = err.Error()
	m.finish()
}

type meterBody struct {
	io.ReadCloser
	m *Meter
}

func (b *meterBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.m.write(p[:n])
	}
	if err != nil {
		if !errors.Is(err, io.EOF) {
			b.m.rec.Error = err.Error()
		}
		b.m.finish()
	}
	return n, err
}

func (b *meterBody) Close() error {
	err := b.ReadCloser.Close()
	b.m.finish()
	return err
}

func (m *Meter) write(p []byte) {
	if !m.stream {
		if m.whole && len(m.body)+len(p) <= maxJSON {
			m.body = append(m.body, p...)
		} else {
			m.whole, m.body = false, nil
		}
		return
	}
	for len(p) > 0 {
		line, rest, hasNL := bytes.Cut(p, []byte{'\n'})
		p = rest
		if !hasNL {
			if m.dropLine || len(m.line)+len(line) > maxEvent {
				m.dropLine, m.line = true, m.line[:0:0]
			} else {
				m.line = append(m.line, line...)
			}
			return
		}
		if m.dropLine || len(m.line)+len(line) > maxEvent {
			m.dropLine, m.line = false, m.line[:0:0]
			continue
		}
		m.line = append(m.line, line...)
		m.event(m.line)
		m.line = m.line[:0]
	}
}

func (m *Meter) event(line []byte) {
	data, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:"))
	if !ok {
		return
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return
	}
	m.ObserveEvent(data)
}

// ObserveEvent accepts the same JSON event in a WebSocket frame or SSE data line.
func (m *Meter) ObserveEvent(data []byte) {
	if m == nil {
		return
	}
	var e event
	if json.Unmarshal(data, &e) != nil {
		return
	}
	// A stream may fail after the upstream has already sent HTTP 200.
	switch e.Type {
	case "error", "response.failed", "response.cancelled", "response.incomplete":
		m.rec.Error = e.Type
	}
	if m.rec.TTFTMs == 0 && e.content(m.rec.API) {
		m.rec.TTFTMs = max(1, time.Since(m.start).Milliseconds())
	}
	m.read(e)
}

// Failed reports the final outcome after the response body has closed.
func (m *Meter) Failed() bool { return m != nil && m.rec.Failed() }

// Complete finishes a request carried over an upgraded connection or without a body.
func (m *Meter) Complete(status int) {
	if m == nil {
		return
	}
	m.rec.Status = status
	m.finish()
}

func (m *Meter) finish() {
	m.once.Do(func() {
		if m.stream && !m.dropLine && len(m.line) > 0 {
			m.event(m.line)
		}
		if !m.stream && m.whole && len(m.body) > 0 {
			var e event
			if json.Unmarshal(m.body, &e) == nil {
				m.read(e)
			}
		}
		m.rec.Ms = time.Since(m.start).Milliseconds()
		m.store.Append(m.rec)
	})
}

type event struct {
	Type     string     `json:"type"`
	Model    string     `json:"model"`
	Usage    *usageJSON `json:"usage"`
	Message  *event     `json:"message"`
	Response *event     `json:"response"`
	Choices  []struct {
		Delta *struct {
			Content   *string         `json:"content"`
			Reasoning *string         `json:"reasoning_content"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
}

type usageJSON struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CacheRead    int64 `json:"cache_read_input_tokens"`
	CacheWrite   int64 `json:"cache_creation_input_tokens"`
	Creation     struct {
		Hour  int64 `json:"ephemeral_1h_input_tokens"`
		Short int64 `json:"ephemeral_5m_input_tokens"`
	} `json:"cache_creation"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	PromptDetails    *struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	InputDetails *struct {
		Cached int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	PromptCacheHit int64 `json:"prompt_cache_hit_tokens"`
}

func (e event) content(api string) bool {
	switch api {
	case "anthropic":
		return e.Type == "content_block_start" || e.Type == "content_block_delta"
	case "responses":
		return strings.HasPrefix(e.Type, "response.") && strings.HasSuffix(e.Type, ".delta") || e.Type == "response.output_item.added"
	default:
		for _, c := range e.Choices {
			if d := c.Delta; d != nil && (d.Content != nil && *d.Content != "" || d.Reasoning != nil && *d.Reasoning != "" || len(d.ToolCalls) > 0 && string(d.ToolCalls) != "null") {
				return true
			}
		}
	}
	return false
}

func (m *Meter) read(e event) {
	for _, inner := range []*event{e.Message, e.Response} {
		if inner != nil {
			m.read(*inner)
		}
	}
	if e.Model != "" {
		m.rec.Served = e.Model
	}
	u := e.Usage
	if u == nil {
		return
	}
	set := func(dst *int64, v int64) {
		if v > 0 {
			*dst = v
		}
	}
	if m.rec.API == "anthropic" {
		set(&m.rec.Input, u.InputTokens)
		set(&m.rec.Output, u.OutputTokens)
		set(&m.rec.CacheRead, u.CacheRead)
		set(&m.rec.CacheWrite, max(u.CacheWrite, u.Creation.Hour+u.Creation.Short))
		set(&m.rec.CacheWrite1h, u.Creation.Hour)
		return
	}
	in, out, cached := u.PromptTokens, u.CompletionTokens, u.PromptCacheHit
	if m.rec.API == "responses" {
		in, out, cached = u.InputTokens, u.OutputTokens, 0
		if u.InputDetails != nil {
			cached = u.InputDetails.Cached
		}
	} else if u.PromptDetails != nil && u.PromptDetails.Cached > 0 {
		cached = u.PromptDetails.Cached
	}
	if in > 0 {
		m.rec.Input = max(int64(0), in-cached)
	}
	set(&m.rec.CacheRead, cached)
	set(&m.rec.Output, out)
}
