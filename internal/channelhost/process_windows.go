package channelhost

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureHostProcess(cmd *exec.Cmd) {
	// The CLI receives console interrupts and shuts the host down over its pipes.
	// Sharing the console would also interrupt Bun before it can close the channel.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
