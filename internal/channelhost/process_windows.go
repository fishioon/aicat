package channelhost

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureHostProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
