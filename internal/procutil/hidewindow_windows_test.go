//go:build windows

package procutil

import (
	"os/exec"
	"testing"
)

func TestHideWindowHidesConsole(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "echo", "hi")
	HideWindow(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr was not set")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow flag is off")
	}
	if cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
		t.Fatal("CREATE_NO_WINDOW is not set")
	}
}

func TestHideWindowKeepsExistingFlags(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	HideWindow(cmd)
	HideWindow(cmd)
	if cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
		t.Fatal("CREATE_NO_WINDOW lost on a second call")
	}
}
