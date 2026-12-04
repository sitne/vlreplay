package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/procutil"
)

const (
	defaultReleasesAPI = "https://api.github.com/repos/sitne/vlreplay/releases?per_page=10"
	defaultReleasesWeb = "https://github.com/sitne/vlreplay/releases"
	httpTimeout        = 20 * time.Second
	downloadTimeout    = 5 * time.Minute
	maxReleasesBytes   = 2 << 20
	maxChecksumsBytes  = 256 << 10
	userAgentPrefix    = "vlreplay-updater/"
)

// maxInstallerBytes bounds the downloaded installer. The current installer is
// about 26 MiB; the limit leaves room to grow while refusing an endless or
// hostile response. It is a variable so tests can lower it.
var maxInstallerBytes int64 = 300 << 20

// updateDir is where installers are downloaded. It is a variable so tests use
// a temporary directory instead of the user's %TEMP% folder.
var updateDir = func() string { return filepath.Join(os.TempDir(), "vlreplay-update") }

// ErrUnsignedInstaller is returned by verifyAuthenticodeSignature on Windows
// when the downloaded installer carries no embedded Authenticode signature
// (TRUST_E_NOSIGNATURE). Callers that have already verified the installer's
// SHA-256 against the release's SHA256SUMS.txt may allow unsigned installers
// unless VLREPLAY_REQUIRE_AUTHENTICODE=1 is set.
var ErrUnsignedInstaller = errors.New("installer is not Authenticode-signed")

// DownloadProgress describes the current stage and byte progress of an in-app
// update download.
type DownloadProgress struct {
	Stage      string // "checksum", "downloading", "verifying", "launching"
	Downloaded int64
	Total      int64 // -1 when Content-Length is unknown
}

// authenticodeCheck verifies the Authenticode signature of the downloaded
// installer. It is a variable so tests can stand in for the Windows API; the
// default fails closed on platforms where the check is unavailable.
var authenticodeCheck = verifyAuthenticodeSignature

// startInstaller launches the verified installer. It is a variable so tests can
// prove the download-and-verify path without executing anything.
//
// Start only waits for the process to be created, so the caller may exit as
// soon as it returns: Windows does not kill a child when its parent exits, and
// the setup is what reopens vlreplay after the install ([Run] in
// packaging/vlreplay.iss).
var startInstaller = func(path string) error {
	return installerCommand(path).Start()
}

// setupCloseApplicationsFlag asks the setup to close a still-running
// vlreplay.exe through Restart Manager before replacing it.
//
// The app exits by itself once this launch succeeds (see nativeui's update
// handoff), so the flag is the safety net that covers a slow shutdown or a
// second running copy — the case that used to end in the installer's
// "セットアップはすべてのアプリケーションを自動的に終了することができませんでした"
// dialog. It is deliberately never paired with /SILENT or /VERYSILENT: those
// hide the Retry/Ignore/Cancel prompt, turning a visible failure into a silent
// one.
const setupCloseApplicationsFlag = "/CLOSEAPPLICATIONS"

// setupLogFlag turns on the setup's log. The bare form is deliberate: it writes
// a dated "Setup Log YYYY-MM-DD #NN.txt" directly into the user's %TEMP%
// directory, so no path (which would contain a space on any account whose
// profile name does) goes on the command line. The fixed-path form (/LOG=...)
// also aborts Setup when the file cannot be created, which would turn a
// diagnosability aid into a failed update.
const setupLogFlag = "/LOG"

// installerCommand builds the setup process. The environment is scrubbed of
// every GitHub token variable so the downloaded installer and its children
// cannot read the updater's credentials.
func installerCommand(path string) *exec.Cmd {
	cmd := exec.Command(path, setupCloseApplicationsFlag, setupLogFlag)
	cmd.Env = scrubTokenEnv(os.Environ())
	procutil.HideWindow(cmd)
	return cmd
}

// ReleaseInfo describes an available GitHub Release update.
type ReleaseInfo struct {
	CurrentVersion     string
	LatestTag          string
	LatestVersion      string
	HTMLURL            string
	InstallerName      string
	InstallerURL       string
	InstallerAPIURL    string
	ChecksumsURL       string
	ChecksumsAPIURL    string
	HasUpdate          bool
	AuthRequiredToView bool
}

type ghRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		URL                string `json:"url"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// CheckLatest queries GitHub Releases for the newest semver release (vX.Y.Z)
// and compares it against currentVersion. Works seamlessly for both private
// repositories (via env token or `gh auth token`) and public repositories: if
// the token is rejected the request is retried anonymously before the updater
// reports that authentication is required.
func CheckLatest(ctx context.Context, currentVersion string) (*ReleaseInfo, error) {
	token := resolveGitHubToken(ctx)
	return checkLatestFrom(ctx, newAPIClient(httpTimeout), defaultReleasesAPI, currentVersion, token, false)
}

func checkLatestFrom(ctx context.Context, client *http.Client, apiURL, currentVersion, token string, allowLoopback bool) (*ReleaseInfo, error) {
	if err := validateGitHubURL(apiURL, allowLoopback); err != nil {
		return nil, err
	}
	resp, err := getWithTokenRetry(ctx, client, apiURL, userAgent(currentVersion), "application/vnd.github+json", token)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	// A 401/404 means the repository is not visible even anonymously, so the
	// UI should offer the release page. A 403 after an authenticated request is
	// treated the same way (the token exists but cannot see the repository);
	// without a token a 403 is a rate limit and is surfaced as an error.
	if statusAuthRequired(resp.StatusCode) || (token != "" && resp.StatusCode == http.StatusForbidden) {
		return &ReleaseInfo{
			CurrentVersion:     cleanVersion(currentVersion),
			HTMLURL:            defaultReleasesWeb,
			AuthRequiredToView: true,
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github releases api http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReleasesBytes))
	if err != nil {
		return nil, err
	}
	var releases []ghRelease
	if err := json.Unmarshal(raw, &releases); err != nil {
		return nil, err
	}

	var best *ghRelease
	var bestVer [3]int
	for i := range releases {
		r := &releases[i]
		if r.Draft || r.Prerelease {
			continue
		}
		v, ok := parseSemver(r.TagName)
		if !ok {
			continue
		}
		if best == nil || compareSemver(v, bestVer) > 0 {
			best = r
			bestVer = v
		}
	}

	info := &ReleaseInfo{CurrentVersion: cleanVersion(currentVersion)}
	if best == nil {
		return info, nil
	}

	info.LatestTag = best.TagName
	info.LatestVersion = fmt.Sprintf("%d.%d.%d", bestVer[0], bestVer[1], bestVer[2])
	info.HTMLURL = best.HTMLURL
	for _, a := range best.Assets {
		low := strings.ToLower(a.Name)
		switch {
		case strings.HasPrefix(low, "vlreplay-setup-") && strings.HasSuffix(low, ".exe"):
			info.InstallerName = a.Name
			info.InstallerURL = a.BrowserDownloadURL
			info.InstallerAPIURL = a.URL
		case low == "sha256sums.txt":
			info.ChecksumsURL = a.BrowserDownloadURL
			info.ChecksumsAPIURL = a.URL
		}
	}

	curVer, curOK := parseSemver(currentVersion)
	if !curOK || compareSemver(bestVer, curVer) > 0 {
		info.HasUpdate = true
	}
	return info, nil
}

// DownloadAndLaunch downloads the Windows setup installer to a temp directory,
// verifies its SHA-256 against the release's SHA256SUMS.txt, and verifies its
// Authenticode signature on Windows.
//
// The checksum path is fail-closed: a release without a checksum manifest, an
// unfetchable or unparsable manifest, a manifest without an entry for the
// installer, or a hash mismatch all abort before any process is started.
// A validly signed installer must also pass WinVerifyTrust. An unsigned
// installer (ErrUnsignedInstaller) is allowed only after the SHA-256 matched,
// unless VLREPLAY_REQUIRE_AUTHENTICODE=1; tampered or untrusted signatures
// always abort.
func DownloadAndLaunch(ctx context.Context, info *ReleaseInfo) (string, error) {
	return DownloadAndLaunchWithProgress(ctx, info, nil)
}

// DownloadAndLaunchWithProgress is DownloadAndLaunch with a callback that
// receives stage transitions and download byte progress.
func DownloadAndLaunchWithProgress(ctx context.Context, info *ReleaseInfo, onProgress func(DownloadProgress)) (string, error) {
	if info == nil || (info.InstallerURL == "" && info.InstallerAPIURL == "") {
		return "", errors.New("installer download URL is not available")
	}
	if runtime.GOOS != "windows" {
		return "", errors.New("in-app updates are only supported on Windows")
	}
	token := resolveGitHubToken(ctx)
	return downloadAndLaunchWithProgress(ctx, newDownloadClient(false), info, token, false, onProgress)
}

// downloadAndLaunchWith is DownloadAndLaunch with an injected HTTP client so
// the tests can serve assets from an httptest server.
func downloadAndLaunchWith(ctx context.Context, client *http.Client, info *ReleaseInfo, token string, allowLoopback bool) (string, error) {
	return downloadAndLaunchWithProgress(ctx, client, info, token, allowLoopback, nil)
}

func downloadAndLaunchWithProgress(ctx context.Context, client *http.Client, info *ReleaseInfo, token string, allowLoopback bool, onProgress func(DownloadProgress)) (string, error) {
	report := func(p DownloadProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	if info == nil || (info.InstallerURL == "" && info.InstallerAPIURL == "") {
		return "", errors.New("installer download URL is not available")
	}
	name := filepath.Base(strings.TrimSpace(info.InstallerName))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "", errors.New("release does not name the installer asset to download")
	}

	// Fail closed on a missing checksum manifest: the installer must never be
	// executed without an expected hash.
	if strings.TrimSpace(info.ChecksumsURL) == "" && strings.TrimSpace(info.ChecksumsAPIURL) == "" {
		return "", errors.New("release does not publish SHA256SUMS.txt; refusing to run an unverified installer")
	}
	for _, rawURL := range []string{info.InstallerURL, info.InstallerAPIURL, info.ChecksumsURL, info.ChecksumsAPIURL} {
		if strings.TrimSpace(rawURL) == "" {
			continue
		}
		if err := validateGitHubURL(rawURL, allowLoopback); err != nil {
			return "", err
		}
	}

	report(DownloadProgress{Stage: "checksum", Total: -1})
	expectedHash, err := fetchExpectedSHA256(ctx, client, info, token, name, allowLoopback)
	if err != nil {
		return "", fmt.Errorf("checksum manifest: %w", err)
	}

	dir := updateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, name)
	tmp := dest + ".download"
	_ = os.Remove(tmp)
	_ = os.Remove(dest)
	cleanStaleInstallers(dir, name)
	defer func() { _ = os.Remove(tmp) }()

	resp, err := openAsset(ctx, client, info.InstallerURL, info.InstallerAPIURL, token, userAgent(info.CurrentVersion), "application/octet-stream", allowLoopback)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxInstallerBytes {
		return "", fmt.Errorf("installer is too large: %d bytes (limit %d)", resp.ContentLength, maxInstallerBytes)
	}

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	totalBytes := resp.ContentLength
	report(DownloadProgress{Stage: "downloading", Downloaded: 0, Total: totalBytes})
	h := sha256.New()
	pw := &progressWriter{
		w:        io.MultiWriter(f, h),
		total:    totalBytes,
		interval: 80 * time.Millisecond,
		report:   report,
	}
	written, copyErr := io.Copy(pw, io.LimitReader(resp.Body, maxInstallerBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if written > maxInstallerBytes {
		return "", fmt.Errorf("installer is too large: more than %d bytes", maxInstallerBytes)
	}
	report(DownloadProgress{Stage: "verifying", Downloaded: written, Total: totalBytes})

	actualHash := hex.EncodeToString(h.Sum(nil))
	// Unconditional: expectedHash is non-empty because the manifest fetch above
	// either returned a hash or an error.
	if expectedHash == "" || !strings.EqualFold(actualHash, expectedHash) {
		return "", fmt.Errorf("installer SHA-256 mismatch: expected %s, got %s", expectedHash, actualHash)
	}
	if err := authenticodeCheck(tmp); err != nil {
		// Allow unsigned installers only after SHA-256 against GitHub's
		// SHA256SUMS.txt has passed, unless strict Authenticode is requested.
		// Invalid, tampered, or untrusted signatures still fail closed.
		if !errors.Is(err, ErrUnsignedInstaller) || strings.TrimSpace(os.Getenv("VLREPLAY_REQUIRE_AUTHENTICODE")) == "1" {
			return "", fmt.Errorf("installer signature: %w", err)
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	report(DownloadProgress{Stage: "launching", Downloaded: written, Total: totalBytes})
	if err := startInstaller(dest); err != nil {
		return dest, fmt.Errorf("launch installer: %w", err)
	}
	return dest, nil
}

// fetchExpectedSHA256 fetches the release's SHA256SUMS.txt and returns the hash
// for filename. A missing manifest, a missing entry and a malformed entry are
// all errors.
func fetchExpectedSHA256(ctx context.Context, client *http.Client, info *ReleaseInfo, token, filename string, allowLoopback bool) (string, error) {
	resp, err := openAsset(ctx, client, info.ChecksumsURL, info.ChecksumsAPIURL, token, userAgent(info.CurrentVersion), "application/octet-stream", allowLoopback)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumsBytes))
	if err != nil {
		return "", err
	}
	return parseChecksumManifest(raw, filename)
}

// parseChecksumManifest returns the lowercase SHA-256 for filename from the
// contents of a SHA256SUMS.txt file. It accepts the `sha256sum -b` form where
// the file name is prefixed with '*'.
func parseChecksumManifest(manifest []byte, filename string) (string, error) {
	want := strings.ToLower(filepath.Base(strings.TrimSpace(filename)))
	if want == "" || want == "." {
		return "", errors.New("checksum manifest: no installer file name to look up")
	}
	for _, line := range strings.Split(string(manifest), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		entryName := strings.ToLower(filepath.Base(strings.TrimPrefix(fields[len(fields)-1], "*")))
		if entryName != want {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isHexSHA256(sum) {
			return "", fmt.Errorf("checksum manifest has a malformed SHA-256 for %s: %q", filename, fields[0])
		}
		return sum, nil
	}
	return "", fmt.Errorf("checksum manifest has no entry for %s", filename)
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}

// cleanStaleInstallers removes installers downloaded by earlier runs, except
// the one this run is about to fetch. Files locked by a still-running
// installer are left alone (the removal error is ignored).
func cleanStaleInstallers(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == keep || name == keep+".download" {
			continue
		}
		if strings.HasPrefix(name, "vlreplay-setup-") || strings.HasSuffix(name, ".download") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func parseSemver(raw string) ([3]int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	// Treat 0.0.0 (rolling dev builds like 0.0.0-abc1234) as older than any release.
	if out == [3]int{0, 0, 0} {
		return out, false
	}
	return out, true
}

func compareSemver(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

type progressWriter struct {
	w        io.Writer
	written  int64
	total    int64
	lastEmit time.Time
	interval time.Duration
	report   func(DownloadProgress)
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n, err := pw.w.Write(p)
	if n > 0 {
		pw.written += int64(n)
		now := time.Now()
		if pw.lastEmit.IsZero() || now.Sub(pw.lastEmit) >= pw.interval || (pw.total > 0 && pw.written >= pw.total) {
			pw.lastEmit = now
			pw.report(DownloadProgress{
				Stage:      "downloading",
				Downloaded: pw.written,
				Total:      pw.total,
			})
		}
	}
	return n, err
}
