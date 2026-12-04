package vrf

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// TestRecordInstalledVRFKitHashRoundTrips is the regression test for the
// sidecar that made every launch after the first refuse to use the vrfkit it
// had just downloaded: the recorded hash has to be the binary's own, because
// verifyInstalledVRFKit hashes the bytes it is about to run.
func TestRecordInstalledVRFKitHashRoundTrips(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "vrfkit.exe")
	bin := []byte("vrfkit-binary-bytes")
	if err := os.WriteFile(binPath, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := recordInstalledVRFKitHash(binPath, bin); err != nil {
		t.Fatalf("recordInstalledVRFKitHash: %v", err)
	}
	if err := verifyInstalledVRFKit(binPath); err != nil {
		t.Fatalf("verifyInstalledVRFKit rejected the hash recordInstalledVRFKitHash wrote: %v", err)
	}
}

// TestVerifyInstalledVRFKitRejectsArchiveHash pins the shape of the bug: the
// archive hash is not the extracted binary's hash, so recording it must fail
// verification rather than pass by accident.
func TestVerifyInstalledVRFKitRejectsArchiveHash(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "vrfkit.exe")
	if err := os.WriteFile(binPath, []byte("extracted-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	archiveSum := sha256.Sum256([]byte("the zip the binary came in"))
	if err := os.WriteFile(binPath+".sha256", []byte(hex.EncodeToString(archiveSum[:])+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstalledVRFKit(binPath); err == nil {
		t.Fatal("verifyInstalledVRFKit accepted the archive hash for the extracted binary")
	}
}
