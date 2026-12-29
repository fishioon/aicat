package channelplugin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatestAgentVersion(t *testing.T) {
	const name = "@openai/codex"
	for _, tc := range []struct{ label, response, want string }{
		{"current", `{"name":"@openai/codex","version":"0.9.0"}`, "0.9.0"},
		{"newer", `{"name":"@openai/codex","version":"0.10.0"}`, "0.10.0"},
		{"behind", `{"name":"@openai/codex","version":"0.8.0"}`, ""},
		{"other package", `{"name":"other","version":"1.0.0"}`, ""},
		{"invalid version", `{"name":"@openai/codex","version":"latest"}`, ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/@openai/codex/latest" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				w.Write([]byte(tc.response))
			}))
			defer server.Close()
			s := Status{Installed: true, InstalledVersion: "0.9.0", Descriptor: Descriptor{
				ID: "codex", Format: AgentFormat, Package: name, Registry: server.URL,
			}}
			got, err := s.LatestAgentVersion(t.Context())
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}
