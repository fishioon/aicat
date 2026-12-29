package requestmeta

import (
	"context"
	"net"
	"net/http"
	"strings"
)

const LocalHost = "ai.cat"

func IsLocalAuthority(authority string) bool {
	if host, _, err := net.SplitHostPort(authority); err == nil {
		authority = host
	}
	return strings.EqualFold(strings.TrimSuffix(authority, "."), LocalHost)
}

type controlKey struct{}
type originHandledKey struct{}

func MarkOriginHandled(request *http.Request) {
	*request = *request.WithContext(context.WithValue(request.Context(), originHandledKey{}, true))
}

func OriginHandled(request *http.Request) bool {
	return request.Context().Value(originHandledKey{}) == true
}

func MarkControl(request *http.Request) {
	*request = *request.WithContext(context.WithValue(request.Context(), controlKey{}, true))
}

func IsControl(request *http.Request) bool {
	return request.Context().Value(controlKey{}) == true
}

type agentKey struct{}

func MarkAgent(request *http.Request, id string) {
	*request = *request.WithContext(context.WithValue(request.Context(), agentKey{}, id))
}

func Agent(request *http.Request) string {
	id, _ := request.Context().Value(agentKey{}).(string)
	return id
}
