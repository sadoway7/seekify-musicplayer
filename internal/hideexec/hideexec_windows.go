//go:build windows

package hideexec

import (
	"os/exec"
	"syscall"
)

// configure hides the child's console window on Windows. HideWindow alone
// isn't always honored for console apps spawned from a GUI process, so
// CREATE_NO_WINDOW (0x08000000) is set as well - without this, every
// background ffmpeg/yt-dlp/python call flashes a terminal window.
func configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
