//go:build windows

package sshterm

import (
	"os/exec"
	"syscall"
)

func hideProxyWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
