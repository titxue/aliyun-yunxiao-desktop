//go:build windows

package airunner

import (
	"os/exec"
	"syscall"
)

func hideAIWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
}
