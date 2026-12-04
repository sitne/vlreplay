//go:build !windows

package updater

import "testing"

// TestVerifyAuthenticodeUnavailableFailsClosed documents the non-Windows
// contract: without a platform verifier the updater must refuse to run an
// installer rather than silently skip the check.
func TestVerifyAuthenticodeUnavailableFailsClosed(t *testing.T) {
	if err := verifyAuthenticodeSignature("installer.exe"); err == nil {
		t.Fatal("expected Authenticode verification to fail closed without Windows APIs")
	}
}
