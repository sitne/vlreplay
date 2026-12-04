//go:build windows

package procutil

import (
	"os/exec"
	"syscall"
)

// HideWindow keeps a console child process (vlrr.exe, uv, ffmpeg, …) from
// opening a visible console window when the app itself is a GUI program.
func HideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}
