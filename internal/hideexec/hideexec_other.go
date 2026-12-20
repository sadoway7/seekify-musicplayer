//go:build !windows

package hideexec

import "os/exec"

// configure is a no-op off Windows: console hiding is a Windows-GUI
// process concern only.
func configure(cmd *exec.Cmd) {}
