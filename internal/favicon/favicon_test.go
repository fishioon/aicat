package favicon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFetchSameOrigin(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("followed cross-origin link or redirect to %s", r.URL)
	}))
	defer other.Close()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected authorization")
		}
		switch r.URL.RequestURI() {
		case "/favicon.ico":
			http.Redirect(w, r, other.URL+"/redirect.ico", http.StatusFound)
		case "/":
			http.Redirect(w, r, "/home/", http.StatusFound)
		case "/home/":
			fmt.Fprintf(w, `<link rel="icon" href="%s/icon.png">
				<link rel="icon" href="http://user:pass@%s/private">
				<link rel="shortcut icon" href="site.png?v=1">`, other.URL, r.Host)
		case "/home/site.png?v=1":
			io.WriteString(w, "\x89PNG\r\n\x1a\n")
		default:
			t.Errorf("unexpected request to %s", r.URL)
		}
	}))
	defer site.Close()
	base, err := url.Parse(site.URL + "/api?key=secret")
	if err != nil {
		t.Fatal(err)
	}
	base.User = url.UserPassword("user", "password")
	ctx, cancel := context.WithTimeout(t.Context(), Timeout)
	defer cancel()
	if got := Fetch(ctx, base, nil).DataURL(); got != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("unexpected icon %q", got)
	}
}

func TestReadRejectsInvalidIcons(t *testing.T) {
	for _, body := range []string{"", "<html>Not Found</html>", "GIF89a" + strings.Repeat("x", limit)} {
		if icon := Read(strings.NewReader(body)); icon != nil {
			t.Errorf("accepted invalid icon (%d bytes)", len(icon))
		}
	}
}
