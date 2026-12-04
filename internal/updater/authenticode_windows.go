//go:build windows

package updater

import (
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// trustENoSignature is WinVerifyTrust's TRUST_E_NOSIGNATURE HRESULT (0x800B0100),
// returned when an executable has no embedded Authenticode signature at all.
const trustENoSignature = windows.Errno(0x800B0100)

// verifyAuthenticodeSignature checks the Authenticode signature of path with
// WinVerifyTrust. It returns nil only for a signature whose certificate chain
// the OS trusts. An unsigned file returns ErrUnsignedInstaller; callers decide
// whether a SHA-256-verified unsigned installer is acceptable. Tampered or
// untrusted signatures are always errors.
//
// Revocation is not checked online (WTD_REVOKE_NONE) so an offline machine can
// still update; the chain of trust and the file digest are still verified.
func verifyAuthenticodeSignature(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	filePath, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return err
	}
	fileInfo := windows.WinTrustFileInfo{
		Size:     uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})),
		FilePath: filePath,
	}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&fileInfo),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
	}
	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	// Always release the trust state, whether or not verification succeeded.
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	closeErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if verifyErr != nil {
		if errors.Is(verifyErr, trustENoSignature) {
			return fmt.Errorf("%w: %w", ErrUnsignedInstaller, verifyErr)
		}
		return fmt.Errorf("Authenticode signature check failed (the installer is tampered with or signed by an untrusted certificate): %w", verifyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("Authenticode state cleanup failed: %w", closeErr)
	}
	return nil
}
