//go:build !windows

package procutil

import "os/exec"

// HideWindow is a no-op outside Windows: consoles do not pop up for child
// processes there.
func HideWindow(cmd *exec.Cmd) {}
