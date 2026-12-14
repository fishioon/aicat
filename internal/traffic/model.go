package traffic

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type ID uint64
type BodyID string
type State string
type Point uint8

const (
	Requesting State = "request"
	Responding State = "response"
	Completed  State = "completed"
	Failed     State = "failed"
	Canceled   State = "canceled"
)

const (
	RequestReceived Point = iota
	RequestSent
	ResponseReceived
	ResponseSent
)

var (
	ErrNotFound       = errors.New("traffic: not found or expired")
	ErrClosed         = errors.New("traffic: service closed")
	ErrSlowSubscriber = errors.New("traffic: subscriber overflow; watch again")
)

type Options struct {
	MaxRecords                      int
	MaxBodyBytes, MaxTotalBodyBytes int64
	SubscriberBuffer                int
}

type ClientApp struct {
	Name     string `json:"name"`
	BundleID string `json:"bundleId,omitempty"`
}

func (a ClientApp) Key() string {
	if a.BundleID != "" {
		return "bundle:" + strings.ToLower(a.BundleID)
	}
	if a.Name != "" {
		return "process:" + strings.ToLower(a.Name)
	}
	return ""
}

type Summary struct {
	ResponseBytes int64         `json:"responseBytes"`
	ID            ID            `json:"id"`
	Revision      uint64        `json:"revision"`
	StartedAt     time.Time     `json:"startedAt"`
	Method        string        `json:"method"`
	URL           string        `json:"url"`
	State         State         `json:"state"`
	StatusCode    int           `json:"statusCode"`
	Duration      time.Duration `json:"durationNs"`
	Error         string        `json:"error,omitempty"`
	Tunnel        bool          `json:"tunnel,omitempty"`
	ClientApp     ClientApp     `json:"clientApp,omitzero"`
	ContentType   string        `json:"contentType,omitempty"`
}

type BodyInfo struct {
	ID       BodyID `json:"id"`
	State    string `json:"state"`
	Observed int64  `json:"observed"`
	Captured int64  `json:"captured"`
}

type Request struct {
	Method string      `json:"method"`
	URL    string      `json:"url"`
	Proto  string      `json:"proto"`
	Header http.Header `json:"headers"`
	Body   BodyInfo    `json:"body"`
}

type Response struct {
	StatusCode int         `json:"statusCode"`
	Proto      string      `json:"proto,omitempty"`
	Header     http.Header `json:"headers"`
	Body       BodyInfo    `json:"body"`
}

type Record struct {
	Summary
	pendingClient    string
	bodyIDs          []BodyID
	RequestReceived  Request   `json:"requestReceived"`
	RequestSent      *Request  `json:"requestSent,omitempty"`
	ResponseReceived *Response `json:"responseReceived,omitempty"`
	ResponseSent     *Response `json:"responseSent,omitempty"`
}

type Query struct {
	Limit        int
	Before       ID
	Host, Method string
	State        State
	Text         string
}

type Page struct {
	Items    []Summary `json:"items"`
	NextPage string    `json:"nextPage,omitempty"`
}

type Body struct {
	Info   BodyInfo
	Reader io.ReadCloser
}

type Start struct {
	At            time.Time
	Request       Request
	Tunnel        bool
	ClientApp     ClientApp
	PendingClient string
}

type Observation struct {
	Point    Point
	Request  *Request
	Response *Response
}

type Completion struct {
	At    time.Time
	State State
	Error string
}

type Change struct {
	Kind string
	ID   ID
}

type storedBody struct {
	owner ID
	info  BodyInfo
	data  []byte
}

func cloneRequest(r Request) Request { r.Header = r.Header.Clone(); return r }

func cloneResponse(r *Response) *Response {
	if r == nil {
		return nil
	}
	c := *r
	c.Header = r.Header.Clone()
	return &c
}

func terminal(s State) bool { return s == Completed || s == Failed || s == Canceled }
