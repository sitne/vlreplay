package nativeui

// Update handoff (updater.go): a successful installer launch must end the app,
// because the setup cannot replace a running vlreplay.exe — that is what showed
// Inno's "セットアップはすべてのアプリケーションを自動的に終了することができませんでした"
// dialog. These tests replace App.exitApp so the handoff is observable without
// killing the test binary, and finishAppUpdate with the two outcomes the
// download job can report.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/updater"
)

// noUpdateExitDelay removes the pause between the handoff and os.Exit.
func noUpdateExitDelay(t *testing.T) {
	t.Helper()
	previous := updateExitDelay
	updateExitDelay = 0
	t.Cleanup(func() { updateExitDelay = previous })
}

// exitRecorder replaces the process exit with a channel that reports its code.
func exitRecorder(a *App) <-chan int {
	exited := make(chan int, 1)
	a.exitApp = func(code int) { exited <- code }
	return exited
}

// TestNewWiresTheUpdateExitHook: production must always have a real exit hook;
// otherwise a successful update would leave the app running and put the user
// back in the failing installer dialog.
func TestNewWiresTheUpdateExitHook(t *testing.T) {
	a := New(testPaths(t))
	if a.exitApp == nil {
		t.Fatal("New did not set exitApp")
	}
}

// TestUpdateHandoffQuitsAfterLaunch: once the installer is running, the app
// stops its export work and ends with code 0 so the setup can replace the exe.
func TestUpdateHandoffQuitsAfterLaunch(t *testing.T) {
	noUpdateExitDelay(t)
	a := New(testPaths(t))
	exited := exitRecorder(a)
	a.update.downloading = true
	a.update.lastError = "stale error"

	a.finishAppUpdate(nil)

	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app did not quit after a successful installer launch")
	}
	if !a.update.launched || !a.update.quitting {
		t.Fatalf("launched=%v quitting=%v, want both set after the handoff", a.update.launched, a.update.quitting)
	}
	if a.update.downloading {
		t.Error("downloading is still set after the handoff")
	}
}

// TestUpdateHandoffFailureKeepsRunning: when the setup could not be started the
// app must stay open with the error on screen. Quitting here would leave the
// user with no app and no installer.
func TestUpdateHandoffFailureKeepsRunning(t *testing.T) {
	noUpdateExitDelay(t)
	a := New(testPaths(t))
	exited := exitRecorder(a)
	a.update.downloading = true

	a.finishAppUpdate(errors.New("launch installer: CreateProcess failed: access denied"))

	select {
	case code := <-exited:
		t.Fatalf("the app quit (%d) although the installer never started", code)
	default:
	}
	if a.update.quitting {
		t.Fatal("a failed launch scheduled the quit")
	}
	if a.update.launched {
		t.Error("launched was set although the installer never started")
	}
	if a.update.downloading {
		t.Error("downloading is still set after the failed job")
	}
	if !strings.Contains(a.update.lastError, "access denied") {
		t.Fatalf("lastError = %q, want the launch error", a.update.lastError)
	}
}

// TestUpdateHandoffCancelKeepsRunning: cancelling the download is not a launch,
// so the app keeps running and reports no error.
func TestUpdateHandoffCancelKeepsRunning(t *testing.T) {
	noUpdateExitDelay(t)
	a := New(testPaths(t))
	exited := exitRecorder(a)
	a.update.downloading = true

	a.finishAppUpdate(context.Canceled)

	select {
	case code := <-exited:
		t.Fatalf("the app quit (%d) after a cancelled download", code)
	default:
	}
	if a.update.quitting {
		t.Fatal("a cancelled download scheduled the quit")
	}
	if a.update.lastError != "" {
		t.Fatalf("a cancelled update was reported as an error: %q", a.update.lastError)
	}
	if a.update.downloading {
		t.Error("downloading is still set after the cancel")
	}
}

// TestUpdateHandoffIgnoresASecondInstall: the button stays clickable for the
// handoff delay, and a second click must not start another download after the
// app has already decided to quit.
func TestUpdateHandoffIgnoresASecondInstall(t *testing.T) {
	a := New(testPaths(t))
	a.update.quitting = true
	a.update.info = &updater.ReleaseInfo{
		LatestTag:     "v9.9.9",
		HasUpdate:     true,
		InstallerURL:  "https://example.invalid/vlreplay-setup-9.9.9-amd64.exe",
		ChecksumsURL:  "https://example.invalid/SHA256SUMS.txt",
		InstallerName: "vlreplay-setup-9.9.9-amd64.exe",
	}

	a.installAppUpdate()

	if a.update.downloading {
		t.Fatal("a second install started during the update handoff")
	}
}

func TestOpenExternalURLRejectsNonHTTPS(t *testing.T) {
	a := &App{openPath: func(string) error { return nil }}
	for _, bad := range []string{"", "http://example.com", "file:///C:/Windows/calc.exe", "calc.exe", "javascript:alert(1)"} {
		if err := openExternalURL(a, bad); err == nil {
			t.Errorf("openExternalURL(%q) = nil, want rejection", bad)
		}
	}
	if err := openExternalURL(a, "https://github.com/sitne/vlreplay/releases"); err != nil {
		t.Errorf("openExternalURL(https) = %v, want nil", err)
	}
}
