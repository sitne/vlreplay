//go:build !windows

package updater

import (
	"errors"
	"runtime"
)

// verifyAuthenticodeSignature fails closed on platforms without Authenticode:
// the updater never executes a downloaded installer it could not verify.
func verifyAuthenticodeSignature(string) error {
	return errors.New("Authenticode signature verification is unavailable on " + runtime.GOOS + "; refusing to run an unverified installer")
}
