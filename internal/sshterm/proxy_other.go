//go:build !windows

package sshterm

import "os/exec"

func hideProxyWindow(*exec.Cmd) {}
