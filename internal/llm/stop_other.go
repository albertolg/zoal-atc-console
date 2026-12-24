//go:build !unix

package llm

import "os/exec"

// stopWithChildren leaves the default, which ends the process that was started.
func stopWithChildren(*exec.Cmd) {}
