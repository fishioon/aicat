package publicfiles

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPublicFilesSecurityAndRoutingProperties(t *testing.T) {
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET"), 0600); err != nil {
		t.Fatalf("write secret: %v", err)
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello"), 0600); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "index.html"), []byte("<h1>ok</h1>"), 0600); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.Symlink(secretPath, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	addon, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	traversalPaths := []string{
		"/public/../secret.txt",
		"/public/sub/../../secret.txt",
		"/public/escape.txt",
		"/public/..\\secret.txt",
		"/public/hello.txt/",
	}
	for _, p := range traversalPaths {
		req := httptest.NewRequest(http.MethodGet, "http://ai.cat"+p, nil)
		req.Host = "ai.cat"
		rec := httptest.NewRecorder()
		addon.AccessProxyServer(req, rec)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %q status=%d body=%q, want 404", p, rec.Code, rec.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodPost, "http://ai.cat/public/hello.txt", nil)
	req.Host = "ai.cat"
	rec := httptest.NewRecorder()
	addon.AccessProxyServer(req, rec)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status=%d, want 405", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "http://ai.cat/public/sub", nil)
	req.Host = "ai.cat"
	rec = httptest.NewRecorder()
	addon.AccessProxyServer(req, rec)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/public/sub/" {
		t.Errorf("dir without slash: status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	req = httptest.NewRequest(http.MethodGet, "http://ai.cat/public/sub/", nil)
	req.Host = "ai.cat"
	rec = httptest.NewRecorder()
	addon.AccessProxyServer(req, rec)
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>ok</h1>" {
		t.Errorf("dir with slash: status=%d body=%q", rec.Code, rec.Body.String())
	}
}
