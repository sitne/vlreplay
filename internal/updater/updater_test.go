package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// stubAuthenticode replaces the signature check for the duration of a test.
func stubAuthenticode(t *testing.T, stub func(string) error) {
	t.Helper()
	previous := authenticodeCheck
	authenticodeCheck = stub
	t.Cleanup(func() { authenticodeCheck = previous })
}

// stubStartInstaller replaces process launching for the duration of a test and
// returns a pointer to the recorded launch paths.
func stubStartInstaller(t *testing.T, err error) *[]string {
	t.Helper()
	previous := startInstaller
	calls := []string{}
	startInstaller = func(path string) error {
		calls = append(calls, path)
		return err
	}
	t.Cleanup(func() { startInstaller = previous })
	return &calls
}

// stubUpdateDir points the download directory at a fresh temp dir.
func stubUpdateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	previous := updateDir
	updateDir = func() string { return dir }
	t.Cleanup(func() { updateDir = previous })
	return dir
}

// stubMaxInstallerBytes lowers the download bound for a test.
func stubMaxInstallerBytes(t *testing.T, limit int64) {
	t.Helper()
	previous := maxInstallerBytes
	maxInstallerBytes = limit
	t.Cleanup(func() { maxInstallerBytes = previous })
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// TestCheckLatestSemverAndAuth covers release selection, draft/prerelease
// filtering, authentication-required detection, and dev-build comparison.
func TestCheckLatestSemverAndAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"tag_name":"latest","prerelease":true,"html_url":"https://example.com/latest","assets":[]},
			{"tag_name":"v0.2.1","prerelease":false,"html_url":"https://example.com/v0.2.1","assets":[
				{"name":"vlreplay-setup-0.2.1-amd64.exe","url":"https://api.github.com/repos/sitne/vlreplay/releases/assets/1","browser_download_url":"https://example.com/setup.exe"},
				{"name":"SHA256SUMS.txt","url":"https://api.github.com/repos/sitne/vlreplay/releases/assets/2","browser_download_url":"https://example.com/SHA256SUMS.txt"}
			]},
			{"tag_name":"v0.2.0","prerelease":false,"html_url":"https://example.com/v0.2.0","assets":[]}
		]`))
	}))
	defer srv.Close()

	// Unauthenticated private repo returns AuthRequiredToView cleanly without error.
	unauth, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.0", "", true)
	if err != nil {
		t.Fatalf("unauth checkLatestFrom: %v", err)
	}
	if !unauth.AuthRequiredToView {
		t.Fatalf("expected AuthRequiredToView=true on 404, got %+v", unauth)
	}

	// Authenticated private repo finds v0.2.1 with API asset URL & checksum URL.
	info, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.0", "test-token", true)
	if err != nil {
		t.Fatalf("checkLatestFrom: %v", err)
	}
	if !info.HasUpdate || info.LatestTag != "v0.2.1" || info.InstallerAPIURL == "" || info.ChecksumsAPIURL == "" {
		t.Fatalf("unexpected update info: %+v", info)
	}

	// Dev rolling build (0.0.0-abc1234) is always older than v0.2.1.
	devInfo, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.0.0-abc1234", "test-token", true)
	if err != nil || !devInfo.HasUpdate {
		t.Fatalf("expected dev build to have update, got %+v err=%v", devInfo, err)
	}

	// Same version reports HasUpdate=false.
	same, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.1", "test-token", true)
	if err != nil || same.HasUpdate {
		t.Fatalf("expected HasUpdate=false for current 0.2.1, got %+v err=%v", same, err)
	}
}

// TestCheckLatestRetriesAnonymouslyOnRejectedToken: a stale token must not turn
// a now-public repository into "private". The authenticated request is
// rejected, the anonymous retry succeeds, and the update is reported.
func TestCheckLatestRetriesAnonymouslyOnRejectedToken(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"tag_name":"v0.2.2","html_url":"https://example.com/v0.2.2","assets":[]}]`))
	}))
	defer srv.Close()

	info, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.1", "stale-token", true)
	if err != nil {
		t.Fatalf("checkLatestFrom: %v", err)
	}
	if info.AuthRequiredToView {
		t.Fatalf("stale token must not report AuthRequiredToView when anonymous access works: %+v", info)
	}
	if !info.HasUpdate || info.LatestTag != "v0.2.2" {
		t.Fatalf("unexpected update info: %+v", info)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2 (authenticated, then anonymous retry)", got)
	}
}

// TestCheckLatestPrivateAfterRetry: when the anonymous retry is also rejected,
// the updater reports AuthRequiredToView (the UI then opens the release page).
func TestCheckLatestPrivateAfterRetry(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	info, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.1", "token", true)
	if err != nil {
		t.Fatalf("403 after anonymous retry must be a clear auth-required result, got err %v", err)
	}
	if !info.AuthRequiredToView {
		t.Fatalf("expected AuthRequiredToView, got %+v", info)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
}

// TestCheckLatestRateLimitedIsAnError: a 403 without a token is a rate limit,
// not a private repository; surfacing it as an error lets nativeui show why.
func TestCheckLatestRateLimitedIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	if _, err := checkLatestFrom(context.Background(), srv.Client(), srv.URL, "0.2.1", "", true); err == nil {
		t.Fatal("expected an error for anonymous 403")
	}
}

// TestCheckLatestRejectsUntrustedURL: the API URL is validated before any
// request (a plain-http non-GitHub host is refused).
func TestCheckLatestRejectsUntrustedURL(t *testing.T) {
	if _, err := checkLatestFrom(context.Background(), http.DefaultClient, "http://evil.example/releases", "0.2.1", "", false); err == nil {
		t.Fatal("expected non-HTTPS, non-GitHub API URL to be refused")
	}
}

func newUpdateTestServer(t *testing.T, payload []byte, manifest string) (*httptest.Server, *int32, *int32) {
	t.Helper()
	var installerRequests, manifestRequests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			atomic.AddInt32(&manifestRequests, 1)
			if manifest == "" {
				http.Error(w, "missing", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(manifest))
		case "/installer.exe":
			atomic.AddInt32(&installerRequests, 1)
			_, _ = w.Write(payload)
		case "/redirect":
			atomic.AddInt32(&installerRequests, 1)
			http.Redirect(w, r, "https://evil.example/installer.exe", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &installerRequests, &manifestRequests
}

func updateInfo(srvURL string) *ReleaseInfo {
	return &ReleaseInfo{
		CurrentVersion: "0.2.1",
		LatestTag:      "v0.2.2",
		InstallerName:  "vlreplay-setup-0.2.2-amd64.exe",
		InstallerURL:   srvURL + "/installer.exe",
		ChecksumsURL:   srvURL + "/SHA256SUMS.txt",
		HasUpdate:      true,
	}
}

func downloadTestClient(srv *httptest.Server) *http.Client {
	client := srv.Client()
	client.CheckRedirect = redirectChecker(true)
	return client
}

// TestDownloadBlocksOnMissingChecksumManifest: no SHA256SUMS.txt asset means no
// download and no execution.
func TestDownloadBlocksOnMissingChecksumManifest(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	srv, installerRequests, _ := newUpdateTestServer(t, payload, "")
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	info := updateInfo(srv.URL)
	info.ChecksumsURL = ""
	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), info, "", true)
	if err == nil || !strings.Contains(err.Error(), "SHA256SUMS") {
		t.Fatalf("expected a fail-closed SHA256SUMS error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
	if got := atomic.LoadInt32(installerRequests); got != 0 {
		t.Fatalf("installer was downloaded %d time(s) before the checksum check", got)
	}
}

// TestDownloadBlocksOnUnfetchableManifest: a 500 on the manifest aborts.
func TestDownloadBlocksOnUnfetchableManifest(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	srv, installerRequests, _ := newUpdateTestServer(t, payload, "")
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "checksum manifest") {
		t.Fatalf("expected a checksum manifest error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
	if got := atomic.LoadInt32(installerRequests); got != 0 {
		t.Fatalf("installer was downloaded despite the broken manifest")
	}
}

// TestDownloadBlocksOnMissingChecksumEntry: a manifest without the installer's
// line is a hard failure.
func TestDownloadBlocksOnMissingChecksumEntry(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	manifest := strings.Repeat("a", 64) + "  some-other-file.exe\n"
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "no entry") {
		t.Fatalf("expected a missing-entry error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
}

// TestDownloadBlocksOnMalformedChecksumEntry: a non-hex hash is refused.
func TestDownloadBlocksOnMalformedChecksumEntry(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	manifest := "not-a-sha256  vlreplay-setup-0.2.2-amd64.exe\n"
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("expected a malformed-hash error, got %v", err)
	}
}

// TestDownloadBlocksOnChecksumMismatch: a wrong hash deletes the download and
// never executes it.
func TestDownloadBlocksOnChecksumMismatch(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	dir := stubUpdateDir(t)
	manifest := strings.Repeat("f", 64) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected a SHA-256 mismatch error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("temp download was not cleaned up: %v", entries)
	}
}

// TestDownloadBlocksOnUnsignedInstaller: a matching checksum is not enough; the
// Authenticode check must pass before anything is executed.
func TestDownloadBlocksOnUnsignedInstaller(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	manifest := sha256Hex(payload) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	dir := stubUpdateDir(t)
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(string) error { return errors.New("TRUST_E_NOSIGNATURE") })
	launches := stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("expected a signature error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("temp download was not cleaned up: %v", entries)
	}
}

// TestDownloadBlocksOnOversizedInstaller: the download is bounded.
func TestDownloadBlocksOnOversizedInstaller(t *testing.T) {
	payload := []byte(strings.Repeat("x", 4096))
	manifest := sha256Hex(payload) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	dir := stubUpdateDir(t)
	stubMaxInstallerBytes(t, 1024)
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected a size-limit error, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("temp download was not cleaned up: %v", entries)
	}
}

// TestDownloadRejectsUntrustedURLs: non-HTTPS and non-GitHub installer URLs are
// refused before any request.
func TestDownloadRejectsUntrustedURLs(t *testing.T) {
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	stubStartInstaller(t, nil)

	for _, rawURL := range []string{"http://evil.example/x.exe", "https://evil.example/x.exe", "ftp://github.com/x.exe"} {
		info := &ReleaseInfo{InstallerName: "vlreplay-setup-0.2.2-amd64.exe", InstallerURL: rawURL, ChecksumsURL: "https://github.com/sitne/vlreplay/releases/download/v0.2.2/SHA256SUMS.txt"}
		if _, err := downloadAndLaunchWith(context.Background(), http.DefaultClient, info, "", false); err == nil {
			t.Errorf("URL %q was not refused", rawURL)
		}
	}
}

// TestDownloadRejectsRedirectToUntrustedHost: a GitHub asset URL that redirects
// off GitHub is refused by the redirect policy.
func TestDownloadRejectsRedirectToUntrustedHost(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	manifest := sha256Hex(payload) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	launches := stubStartInstaller(t, nil)

	info := updateInfo(srv.URL)
	info.InstallerURL = srv.URL + "/redirect"
	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), info, "", true)
	if err == nil || !strings.Contains(err.Error(), "untrusted host") {
		t.Fatalf("expected the redirect to be refused, got %v", err)
	}
	if len(*launches) != 0 {
		t.Fatalf("installer was launched: %v", *launches)
	}
}

// TestDownloadValidInstallerProceedsWithoutExecuting verifies the whole
// download+verify path with stubbed verification and launch: the file lands in
// the update directory byte-for-byte, and the launch call receives that path.
func TestDownloadValidInstallerProceedsWithoutExecuting(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	dir := stubUpdateDir(t)
	manifest := sha256Hex(payload) + " *vlreplay-setup-0.2.2-amd64.exe\n" // sha256sum -b form
	srv, installerRequests, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(path string) error {
		if _, statErr := os.Stat(path); statErr != nil {
			return statErr
		}
		return nil
	})
	launches := stubStartInstaller(t, nil)

	dest, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err != nil {
		t.Fatalf("downloadAndLaunchWith: %v", err)
	}
	if got := atomic.LoadInt32(installerRequests); got != 1 {
		t.Fatalf("installer requests = %d, want 1", got)
	}
	if len(*launches) != 1 || (*launches)[0] != dest {
		t.Fatalf("launches = %v, want [%q]", *launches, dest)
	}
	if filepath.Dir(dest) != dir {
		t.Fatalf("dest %q is not inside the update dir %q", dest, dir)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read downloaded installer: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("downloaded bytes = %q, want %q", got, payload)
	}
}

// TestDownloadCleansStaleInstallers: leftovers from earlier versions are
// removed while a locked one is left alone (removal errors are ignored).
func TestDownloadCleansStaleInstallers(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	dir := stubUpdateDir(t)
	manifest := sha256Hex(payload) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	stale := filepath.Join(dir, "vlreplay-setup-0.1.0-amd64.exe")
	if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(string) error { return nil })
	stubStartInstaller(t, nil)

	if _, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true); err != nil {
		t.Fatalf("downloadAndLaunchWith: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale installer was not cleaned up: %v", err)
	}
}

// TestFetchExpectedSHA256 covers the manifest parser through the HTTP path.
func TestFetchExpectedSHA256(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	sum := sha256Hex(payload)
	srv, _, _ := newUpdateTestServer(t, payload, sum+"  vlreplay-setup-0.2.2-amd64.exe\r\n")
	info := updateInfo(srv.URL)
	got, err := fetchExpectedSHA256(context.Background(), srv.Client(), info, "", "vlreplay-setup-0.2.2-amd64.exe", true)
	if err != nil || got != sum {
		t.Fatalf("fetchExpectedSHA256 = %q, err=%v; want %q", got, err, sum)
	}
	if _, err := fetchExpectedSHA256(context.Background(), srv.Client(), info, "", "missing.exe", true); err == nil {
		t.Fatal("expected an error for a missing manifest entry")
	}
}

func TestParseChecksumManifest(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	cases := []struct {
		name     string
		manifest string
		filename string
		want     string
		wantErr  string
	}{
		{name: "gnu", manifest: sum + "  app-setup.exe\n", filename: "app-setup.exe", want: sum},
		{name: "binary", manifest: sum + " *app-setup.exe\n", filename: "app-setup.exe", want: sum},
		{name: "crlf", manifest: sum + "  app-setup.exe\r\n", filename: "app-setup.exe", want: sum},
		{name: "comment", manifest: "# generated\n" + sum + "  app-setup.exe\n", filename: "app-setup.exe", want: sum},
		{name: "missing", manifest: sum + "  other.exe\n", filename: "app-setup.exe", wantErr: "no entry"},
		{name: "malformed", manifest: "deadbeef  app-setup.exe\n", filename: "app-setup.exe", wantErr: "malformed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseChecksumManifest([]byte(tc.manifest), tc.filename)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("parseChecksumManifest = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestScrubTokenEnv: no GitHub token variable survives into the installer
// environment, whatever its case.
func TestScrubTokenEnv(t *testing.T) {
	env := []string{
		"PATH=C:\\Windows",
		"GITHUB_TOKEN=secret-1",
		"GH_TOKEN=secret-2",
		"VLREPLAY_GITHUB_TOKEN=secret-3",
		"github_token=secret-4",
		"GH_ENTERPRISE_TOKEN=not-scrubbed",
	}
	clean := scrubTokenEnv(env)
	joined := strings.Join(clean, "\n")
	for _, secret := range []string{"secret-1", "secret-2", "secret-3", "secret-4"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("token variable %s survived scrubbing: %v", secret, clean)
		}
	}
	if !strings.Contains(joined, "PATH=C:\\Windows") || !strings.Contains(joined, "GH_ENTERPRISE_TOKEN=not-scrubbed") {
		t.Fatalf("unrelated environment entries were dropped: %v", clean)
	}
}

// TestInstallerCommandScrubsTokens: the actual spawned installer command is
// built from a scrubbed environment.
func TestInstallerCommandScrubsTokens(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-1")
	t.Setenv("GH_TOKEN", "secret-2")
	t.Setenv("VLREPLAY_GITHUB_TOKEN", "secret-3")
	cmd := installerCommand(filepath.Join(t.TempDir(), "vlreplay-setup.exe"))
	for _, entry := range cmd.Env {
		name := entry
		if i := strings.IndexByte(entry, '='); i >= 0 {
			name = entry[:i]
		}
		if isTokenEnvName(name) {
			t.Fatalf("installer environment still holds %s", name)
		}
	}
}

// TestInstallerCommandClosesRunningApp pins the arguments the setup is launched
// with: it must ask Restart Manager to close a still-running vlreplay.exe (the
// retry behind the app's own exit), it must keep Inno's log so a failed close is
// diagnosable, and it must never be silent — /SILENT or /VERYSILENT would hide
// the Retry/Ignore/Cancel prompt instead of removing it.
func TestInstallerCommandClosesRunningApp(t *testing.T) {
	cmd := installerCommand(filepath.Join(t.TempDir(), "vlreplay-setup.exe"))
	if len(cmd.Args) == 0 {
		t.Fatal("installerCommand built no command line")
	}
	hasClose, hasLog := false, false
	for _, arg := range cmd.Args[1:] {
		switch {
		case arg == setupCloseApplicationsFlag:
			hasClose = true
		case arg == setupLogFlag:
			hasLog = true
		case strings.EqualFold(arg, "/SILENT"), strings.EqualFold(arg, "/VERYSILENT"), strings.EqualFold(arg, "/SUPPRESSMSGBOXES"):
			t.Fatalf("installer is launched silently (%q): a failed close would be invisible", arg)
		}
	}
	if !hasClose {
		t.Fatalf("installer args %q do not ask for %s", cmd.Args[1:], setupCloseApplicationsFlag)
	}
	if !hasLog {
		t.Fatalf("installer args %q do not ask for %s", cmd.Args[1:], setupLogFlag)
	}
}

// TestLaunchFailureIsReported: when the setup process cannot be created the
// download path fails with a wrapped error instead of reporting success, which
// is what keeps the app running and shows the error in the UI.
func TestLaunchFailureIsReported(t *testing.T) {
	payload := []byte("installer-binary-bytes")
	stubUpdateDir(t)
	manifest := sha256Hex(payload) + "  vlreplay-setup-0.2.2-amd64.exe\n"
	srv, _, _ := newUpdateTestServer(t, payload, manifest)
	stubAuthenticode(t, func(string) error { return nil })
	launchErr := errors.New("CreateProcess failed: access denied")
	stubStartInstaller(t, launchErr)

	_, err := downloadAndLaunchWith(context.Background(), downloadTestClient(srv), updateInfo(srv.URL), "", true)
	if err == nil {
		t.Fatal("a failed installer launch was reported as success")
	}
	if !strings.Contains(err.Error(), "launch installer") {
		t.Fatalf("error %q does not say which step failed", err)
	}
	if !errors.Is(err, launchErr) {
		t.Fatalf("error %q does not wrap the launch error", err)
	}
}

// TestTokenNeverAppearsInErrors: authentication failures must not echo the
// token into logs or UI toasts.
func TestTokenNeverAppearsInErrors(t *testing.T) {
	const token = "super-secret-token-value"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error { return nil })
	stubStartInstaller(t, nil)
	info := &ReleaseInfo{
		CurrentVersion: "0.2.1",
		InstallerName:  "vlreplay-setup-0.2.2-amd64.exe",
		InstallerURL:   srv.URL + "/installer.exe",
		ChecksumsURL:   srv.URL + "/SHA256SUMS.txt",
	}
	_, err := downloadAndLaunchWith(context.Background(), srv.Client(), info, token, true)
	if err == nil {
		t.Fatal("expected an authentication error")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error message leaked the token: %v", err)
	}
}

// TestDownloadAndLaunchAPIErrorForNilInfo keeps the exported entry point's
// input validation honest.
func TestDownloadAndLaunchAPIErrorForNilInfo(t *testing.T) {
	if _, err := DownloadAndLaunch(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("expected error for nil ReleaseInfo, got %v", err)
	}
}

func TestParseAndCompareSemver(t *testing.T) {
	if _, ok := parseSemver("0.0.0-abc1234"); ok {
		t.Fatalf("expected 0.0.0 dev build to return ok=false")
	}
	if _, ok := parseSemver("not-a-ver"); ok {
		t.Fatalf("expected invalid version to return ok=false")
	}
	v1, ok := parseSemver("v0.2.0")
	if !ok || v1 != [3]int{0, 2, 0} {
		t.Fatalf("parseSemver(v0.2.0) = %v, %v", v1, ok)
	}
	v2, _ := parseSemver("0.2.1")
	if compareSemver(v1, v2) >= 0 || compareSemver(v2, v1) <= 0 || compareSemver(v1, v1) != 0 {
		t.Fatalf("compareSemver ordering failed for %v vs %v", v1, v2)
	}
}

// TestDownloadAndLaunchUnsignedAllowedAfterSHA256AndProgress checks that an
// unsigned installer (ErrUnsignedInstaller) is allowed once SHA-256 matches
// SHA256SUMS.txt unless VLREPLAY_REQUIRE_AUTHENTICODE=1 is set, and that the
// progress callback receives all four lifecycle stages.
func TestDownloadAndLaunchUnsignedAllowedAfterSHA256AndProgress(t *testing.T) {
	payload := []byte("MZ unsigned-but-sha256-verified-installer-payload")
	sum := sha256.Sum256(payload)
	checksums := fmt.Sprintf("%x *vlreplay-setup-0.3.2-amd64.exe\n", sum)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			w.Write([]byte(checksums))
		case "/vlreplay-setup-0.3.2-amd64.exe":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	stubUpdateDir(t)
	stubAuthenticode(t, func(string) error {
		return fmt.Errorf("%w: no signature", ErrUnsignedInstaller)
	})
	launched := stubStartInstaller(t, nil)

	info := &ReleaseInfo{
		CurrentVersion: "0.3.1",
		LatestTag:      "v0.3.2",
		InstallerName:  "vlreplay-setup-0.3.2-amd64.exe",
		InstallerURL:   srv.URL + "/vlreplay-setup-0.3.2-amd64.exe",
		ChecksumsURL:   srv.URL + "/SHA256SUMS.txt",
	}

	var stages []string
	_, err := downloadAndLaunchWithProgress(context.Background(), srv.Client(), info, "", true, func(p DownloadProgress) {
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
	})
	if err != nil {
		t.Fatalf("expected unsigned installer with valid SHA-256 to succeed, got: %v", err)
	}
	if len(*launched) != 1 {
		t.Fatalf("expected 1 launched installer, got %d", len(*launched))
	}
	wantStages := []string{"checksum", "downloading", "verifying", "launching"}
	if strings.Join(stages, ",") != strings.Join(wantStages, ",") {
		t.Fatalf("progress stages = %v, want %v", stages, wantStages)
	}

	// Strict mode must still fail closed on unsigned installers.
	t.Setenv("VLREPLAY_REQUIRE_AUTHENTICODE", "1")
	if _, err := downloadAndLaunchWithProgress(context.Background(), srv.Client(), info, "", true, nil); err == nil {
		t.Fatal("expected VLREPLAY_REQUIRE_AUTHENTICODE=1 to reject unsigned installer")
	}
}
