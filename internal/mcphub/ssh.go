package mcphub

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/fileio"
)

// The parent is denied by the Room sandbox. Only the matching thread
// receives a read-only exception for its directory.
func (g *Gateway) sshDir(token string) string {
	return filepath.Join(g.sshRoot, fmt.Sprintf("%x", sha256.Sum256([]byte(token))))
}

func (g *Gateway) SSHConfig(addr, room, token string) (string, []string, error) {
	domains, err := g.SSHDomains()
	if err != nil || len(domains) == 0 {
		return "", nil, err
	}
	ap, err := netip.ParseAddrPort(addr)
	if err != nil || ap.Addr().Zone() != "" || strings.ContainsAny(room, "\r\n") || token == "" {
		return "", nil, invalidRoute
	}
	dir := g.sshDir(token)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil || strings.ContainsAny(dir, "'\"%:\r\n") {
		return "", nil, invalidRoute
	}
	patterns := domains
	for _, pattern := range domains {
		patterns = append(patterns, pattern+".")
	}
	config := fmt.Sprintf(`Host %s
  ProxyCommand '%s/connect' %%h %%p
  UserKnownHostsFile "%s/host-%%h"
  StrictHostKeyChecking yes
  GlobalKnownHostsFile /dev/null
  UpdateHostKeys no
  IdentityAgent none
  IdentityFile none
  BatchMode yes
  ConnectTimeout 40
`, strings.Join(patterns, " "), dir, dir)
	for name, content := range map[string]string{
		"auth":   "X-Aicat-Room: " + room + "\r\nProxy-Authorization: Bearer " + token + "\r\n\r\n",
		"config": config,
		"ssh": `#!/bin/sh
exec /usr/bin/ssh -F "${0%/*}/config" "$@"
`,
		"connect": fmt.Sprintf(bridge, ap.Addr(), ap.Port()),
	} {
		path := filepath.Join(dir, name)
		if err := fileio.ReplaceCache(path, []byte(content)); err != nil {
			return "", nil, err
		}
		if name == "connect" || name == "ssh" {
			if err := os.Chmod(path, 0700); err != nil {
				return "", nil, err
			}
		}
	}
	return dir, domains, nil
}

// Send credentials only to the configured local listener, never through argv.
const bridge = `#!/bin/bash
set -eu
exec 4<>/dev/tcp/%s/%d
{
  printf 'CONNECT %%s:%%s HTTP/1.1\r\nHost: %%s:%%s\r\n' "$1" "$2" "$1" "$2"
  /bin/cat "${0%%/*}/auth"
} >&4
IFS= read -r status <&4
case "$status" in
  'HTTP/1.1 200 '*) ;;
  'HTTP/1.1 403 '*) echo 'Gateway denied this Room or destination' >&2; exit 1 ;;
  *) echo 'Gateway could not establish a verified tunnel' >&2; exit 1 ;;
esac
while IFS= read -r h <&4 && [[ "$h" != $'\r' ]]; do :; done
exec 3<&0
/bin/cat <&3 >&4 &
exec /bin/cat <&4
`
