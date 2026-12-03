package listenaddr

import (
	"net/netip"
	"testing"
)

func TestIsLocalUnmapInvariance(t *testing.T) {
	ips := []string{
		"127.0.0.1",
		"::ffff:127.0.0.1",
		"127.0.0.2",
		"::ffff:127.0.0.2",
		"::1",
		"0.0.0.0",
		"::",
		"::ffff:0.0.0.0",
		"8.8.8.8",
		"::ffff:8.8.8.8",
		"224.0.0.1",
		"::ffff:224.0.0.1",
	}
	for _, s := range ips {
		ip := netip.MustParseAddr(s)
		if IsLocal(ip) != IsLocal(ip.Unmap()) {
			t.Errorf("IsLocal(%s) = %v != IsLocal(%s) = %v", ip, IsLocal(ip), ip.Unmap(), IsLocal(ip.Unmap()))
		}
	}
}

func TestClientAddressAndOverlapsProperties(t *testing.T) {
	addrs := []string{
		"127.0.0.1:9981",
		"0.0.0.0:9981",
		"[::1]:9981",
		"[::]:9981",
		"127.0.0.1:8080",
	}
	for _, a := range addrs {
		c := ClientAddress(a)
		ip, port, err := Parse(c)
		if err != nil {
			t.Fatalf("ClientAddress(%q) = %q not parseable: %v", a, c, err)
		}
		if ip.IsUnspecified() {
			t.Errorf("ClientAddress(%q) = %q still unspecified", a, c)
		}
		_, wantPort, _ := Parse(a)
		if port != wantPort {
			t.Errorf("ClientAddress(%q) port=%d want %d", a, port, wantPort)
		}
		if !Overlaps(a, a) {
			t.Errorf("Overlaps(%q, %q) = false", a, a)
		}
		for _, b := range addrs {
			if Overlaps(a, b) != Overlaps(b, a) {
				t.Errorf("Overlaps not symmetric for (%q, %q)", a, b)
			}
		}
	}
}
