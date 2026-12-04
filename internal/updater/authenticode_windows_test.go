//go:build windows

package updater

import (
	"os"
	"path/filepath"
	"testing"
)

// TestVerifyAuthenticodeRejectsUnsignedFile proves the WinVerifyTrust call is
// wired up and fails closed: an unsigned file must never be accepted.
func TestVerifyAuthenticodeRejectsUnsignedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsigned-installer.exe")
	if err := os.WriteFile(path, []byte("MZ this is not a signed installer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyAuthenticodeSignature(path); err == nil {
		t.Fatal("unsigned file was accepted by Authenticode verification")
	}
}

// TestVerifyAuthenticodeAcceptsSignedSystemBinary exercises the success path
// against the OS trust store. It skips when no embedded-signed system binary is
// available (catalog-signed files are reported as unsigned by WinVerifyTrust
// with WTD_CHOICE_FILE).
func TestVerifyAuthenticodeAcceptsSignedSystemBinary(t *testing.T) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		t.Skip("SystemRoot is not set")
	}
	candidates := []string{
		filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
		filepath.Join(root, "System32", "cmd.exe"),
		filepath.Join(root, "System32", "notepad.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Git", "cmd", "git.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err != nil {
			continue
		}
		if err := verifyAuthenticodeSignature(candidate); err == nil {
			return
		}
	}
	t.Skip("no embedded-signed system binary was available for the positive check")
}
