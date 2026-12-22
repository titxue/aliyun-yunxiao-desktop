//go:build !windows

package gitops

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
