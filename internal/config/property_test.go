package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestPublicContentBaseURL(t *testing.T) {
	home := t.TempDir()
	load := func(base string) (*PublicContent, error) {
		data := "gateway:\n  public:\n    directory: " + strconv.Quote(home) + "\n    baseUrl: " + strconv.Quote(base) + "\n"
		if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(home)
		return cfg.Gateway.Public, err
	}
	for base, want := range map[string]string{
		"":                           "",
		"https://example.org/pages":  "https://example.org/pages/",
		"https://example.org/pages/": "https://example.org/pages/",
		"http://localhost:8080":      "http://localhost:8080/",
	} {
		files, err := load(base)
		if err != nil || files == nil || files.Directory != home || files.BaseURL != want {
			t.Errorf("baseUrl %q: got %+v, %v", base, files, err)
		}
	}
	for _, base := range []string{"/public", "file:///tmp", "https://", "https://user:pass@example.org", "https://example.org/?token=t", "https://example.org/#part"} {
		if _, err := load(base); err == nil || !strings.Contains(err.Error(), "gateway.public.baseUrl") {
			t.Errorf("expected invalid baseUrl %q to be rejected, got %v", base, err)
		}
	}
}

func TestInterceptHost(t *testing.T) {
	for raw, want := range map[string]string{" *.Example.COM. ": "*.example.com", "例子.测试": "xn--fsqu00a.xn--0zwm56d", "[2001:db8::1]": "2001:db8::1", "127.0.0.1": "127.0.0.1"} {
		for _, input := range []string{raw, want} {
			if got, err := InterceptHost(input); err != nil || got != want {
				t.Errorf("InterceptHost(%q) = %q, %v want %q", input, got, err, want)
			}
		}
	}
	cases := []string{
		"*.127.0.0.1", "*.*.foo", "*. ", "ex*ample.com", "example.com:80", "bad/url",
		"[127.0.0.1",
		"127.0.0.1]",
		"[[127.0.0.1]]",
		"[::1",
		"::1]",
		"[[::1]",
		"[::1]]",
	}
	for _, raw := range cases {
		if got, err := InterceptHost(raw); err == nil {
			t.Errorf("InterceptHost(%q) = %q, want error", raw, got)
		}
	}
}

func TestHostCanonicalizesIPv6ConsistentlyWithInterceptHost(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"[::1]", "::1"},
		{"[::1]:443", "::1"},
		{"0:0:0:0:0:0:0:1", "::1"},
		{"[0:0:0:0:0:0:0:1]:8443", "::1"},
		{"2001:0db8::1", "2001:db8::1"},
		{"[2001:0db8::1]:443", "2001:db8::1"},
		{"Example.COM.:443", "example.com"},
	}
	for _, tc := range cases {
		if got := Host(tc.raw); got != tc.want {
			t.Errorf("Host(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestSetInterceptEnabledRoundTrip(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatalf("Load init: %v", err)
	}
	entries := []string{"api.example.com", "*.sub.example.com", "127.0.0.1", "[::1]", "2001:0db8::1"}
	for _, entry := range entries {
		canon, err := InterceptHost(entry)
		if err != nil {
			t.Fatalf("InterceptHost(%q): %v", entry, err)
		}
		if err := SetInterceptEnabled(home, entry, true); err != nil {
			t.Fatalf("enable %q: %v", entry, err)
		}
		if err := SetInterceptEnabled(home, entry, true); err != nil {
			t.Fatalf("re-enable %q: %v", entry, err)
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		count := 0
		for _, h := range cfg.Gateway.InterceptHosts {
			if h == canon {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("after double enable %q: count=%d hosts=%v", entry, count, cfg.Gateway.InterceptHosts)
		}
		if err := SetInterceptEnabled(home, entry, false); err != nil {
			t.Fatalf("disable %q: %v", entry, err)
		}
		cfg, err = Load(home)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		for _, h := range cfg.Gateway.InterceptHosts {
			if Host(h) == canon {
				t.Fatalf("after disable %q: still present in %v", entry, cfg.Gateway.InterceptHosts)
			}
		}
	}
}
