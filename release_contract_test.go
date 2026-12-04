package main

import (
	"strings"
	"testing"
)

// TestInstallerContract pins the installer behaviours that were fixed:
// the install directory follows the elevation mode ({autopf}), the .vrf
// association is restored by [Code] instead of being deleted unconditionally,
// and the uninstall entry has an icon. Reading the script here means a future
// edit cannot silently reintroduce the admin-override/HKA mismatch or the
// irreversible association rewrite.
//
// It also pins the in-app update flow: the setup may close a still-running
// vlreplay.exe (CloseApplications), it must not rely on Restart Manager to
// restart the app (RestartApplications=no), and it must relaunch vlreplay from
// [Run] after the install — the app exits itself once the setup is up, so that
// entry is the only thing that brings it back.
func TestInstallerContract(t *testing.T) {
	iss := readRepoFile(t, "packaging/vlreplay.iss")
	required := []string{
		`DefaultDirName={autopf}\vlreplay`,
		`UninstallDisplayIcon={app}\vlreplay.exe`,
		`PrivilegesRequired=lowest`,
		`Name: "vrfassoc"`,
		`VrfBackupKey`,
		`VrfRestore`,
		`Software\Classes\vlreplay.VRFFile`,
		`CloseApplications=yes`,
		`RestartApplications=no`,
		`Filename: "{app}\vlreplay.exe"; Description: "{cm:LaunchProgram,vlreplay}"; Flags: nowait postinstall skipifsilent`,
		`ShouldRelaunchAfterSilentUpdate`,
	}
	for _, want := range required {
		if !strings.Contains(iss, want) {
			t.Errorf("packaging/vlreplay.iss is missing %q", want)
		}
	}
	forbidden := []string{
		`DefaultDirName={localappdata}\Programs\vlreplay`, // mismatched with HKA under an admin install
		`Root: HKA; Subkey: "Software\Classes\.vrf"`,      // must be managed in [Code] so it can be restored
	}
	for _, bad := range forbidden {
		if strings.Contains(iss, bad) {
			t.Errorf("packaging/vlreplay.iss still contains the old/mismatched setting %q", bad)
		}
	}
	if strings.Contains(iss, "uninsdeletevalue") {
		t.Errorf("packaging/vlreplay.iss deletes a registry value unconditionally; the .vrf association must be restored in [Code]")
	}
}

// TestReleaseWorkflowContract pins the release pipeline guarantees: the release
// is gated, publishes from a version-checked tree, builds the exe with mygo so
// it has PE resources, pins its third-party inputs, enforces the pre-bake and
// never cancels a publish mid-upload.
func TestReleaseWorkflowContract(t *testing.T) {
	workflow := readRepoFile(t, ".github/workflows/release.yml")
	required := []string{
		"needs: preflight",
		"cancel-in-progress: false",
		"Assert tag equals VERSION",
		"go tool mygo build",
		"packaging/vrfkit.sha256",
		"choco install innosetup --version=",
		"sync-assets failed with exit code",
		"delete-asset",
		"Get-Content VERSION",
		"main.appVersionOverride",
	}
	for _, want := range required {
		if !strings.Contains(workflow, want) {
			t.Errorf(".github/workflows/release.yml is missing %q", want)
		}
	}
	// Actions must be pinned to a commit SHA, not a floating major tag.
	for _, action := range []string{"actions/checkout@", "actions/setup-go@", "actions/upload-artifact@"} {
		index := strings.Index(workflow, action)
		if index < 0 {
			t.Errorf(".github/workflows/release.yml does not use %s", strings.TrimSuffix(action, "@"))
			continue
		}
		rest := workflow[index+len(action):]
		hash := rest
		if end := strings.IndexAny(rest, " \r\n#"); end >= 0 {
			hash = rest[:end]
		}
		if len(hash) < 40 || strings.HasPrefix(hash, "v") {
			t.Errorf("%s is not pinned to a 40-character commit SHA (got %q)", action, hash)
		}
	}
	if strings.Contains(workflow, "cancel-in-progress: true") {
		t.Error(".github/workflows/release.yml must not cancel an in-progress publish")
	}
}
