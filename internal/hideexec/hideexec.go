// Package hideexec wraps exec so child processes (ffmpeg, yt-dlp, python)
// never flash console windows while the Windows desktop app runs as a
// background GUI process. No-op on other platforms.
package hideexec

import (
	"context"
	"os/exec"
)

// Command is exec.Command with console hiding configured.
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...) //nolint:gosec // call sites pin their binaries
	configure(cmd)
	return cmd
}

// CommandContext is exec.CommandContext with console hiding configured.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // call sites pin their binaries
	configure(cmd)
	return cmd
}
