//go:build !windows

package airunner

import "os/exec"

func hideAIWindow(cmd *exec.Cmd) {}
