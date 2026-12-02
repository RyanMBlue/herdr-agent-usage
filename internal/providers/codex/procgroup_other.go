//go:build !unix

package codex

import "os/exec"

// stopProcessGroupOnCancel keeps exec's default (stop the process only)
// where process groups are not available.
func stopProcessGroupOnCancel(*exec.Cmd) {}

func stopProcessGroup(*exec.Cmd) {}
