//go:build unix

package llm

import (
	"os/exec"
	"syscall"
)

// stopWithChildren makes a call that ran out of time end with every process it
// started. Codex installed from npm is a script that starts the real program,
// and killing the script alone leaves that one running.
func stopWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
