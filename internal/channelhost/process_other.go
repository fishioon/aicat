//go:build !windows

package channelhost

import "os/exec"

func configureHostProcess(*exec.Cmd) {}
