package config

import (
	"math/rand"
	"net"
	"strings"
	"testing"
)

func TestInterceptHostProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-.*:[]/\\?#@ \t")
	for range 2000 {
		n := rng.Intn(40)
		var b strings.Builder
		for range n {
			b.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		raw := b.String()
		got, err := InterceptHost(raw)
		if err != nil {
			continue
		}
		again, err2 := InterceptHost(got)
		if err2 != nil || again != got {
			t.Fatalf("InterceptHost not idempotent: raw=%q got=%q again=%q err=%v", raw, got, again, err2)
		}
		if strings.HasPrefix(got, "*.") {
			rest := got[2:]
			if strings.Contains(rest, "*") || net.ParseIP(rest) != nil {
				t.Fatalf("invalid wildcard accepted: raw=%q got=%q", raw, got)
			}
		} else if strings.Contains(got, "*") {
			t.Fatalf("non-leading wildcard accepted: raw=%q got=%q", raw, got)
		}
	}
}

func TestInterceptHostRejectsUnbalancedBrackets(t *testing.T) {
	cases := []string{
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
