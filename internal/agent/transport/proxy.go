package transport

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Git tries to store the proxy password after a successful request. An Agent
// can inherit AICat's temporary label even when launched by a different build.
func ProtectProxyCredentials(env []string) []string {
	seen := make(map[string]bool)
	for _, pair := range env {
		name, raw, _ := strings.Cut(pair, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		default:
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || u.Port() == "" || u.User.Username() != "aicat" || seen[u.Host] {
			continue
		}
		ip, _ := netip.ParseAddr(u.Hostname())
		password, _ := u.User.Password()
		if password == "" || (!ip.IsLoopback() && !strings.EqualFold(u.Hostname(), "localhost")) {
			continue
		}
		env = skipProxyCredential(env, u.Host)
		seen[u.Host] = true
	}
	return env
}

// Reset helpers only for this proxy user and endpoint. Keep repository helpers.
func skipProxyCredential(env []string, host string) []string {
	count, pos := 0, -1
	for i, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		if strings.EqualFold(name, "GIT_CONFIG_COUNT") {
			n, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return env
			}
			count, pos = int(n), i
		}
	}
	if pos == -1 {
		pos = len(env)
		env = append(env, "")
	}
	env[pos] = "GIT_CONFIG_COUNT=" + strconv.Itoa(count+1)
	index := strconv.Itoa(count)
	return append(env, "GIT_CONFIG_KEY_"+index+"=credential.http://aicat@"+host+".helper", "GIT_CONFIG_VALUE_"+index+"=")
}
