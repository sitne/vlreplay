package updater

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/procutil"
)

// githubTokenEnvVars are the environment variables the updater reads for a
// private-repository token, in order. They are also the variables scrubbed from
// the environment of the spawned installer (see scrubTokenEnv), so a token
// given to vlreplay never leaks into the downloaded setup process.
var githubTokenEnvVars = []string{"VLREPLAY_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"}

// githubDownloadHosts are the hosts a release asset may be served from.
// browser_download_url and asset API URLs redirect to *.githubusercontent.com.
var githubDownloadHosts = map[string]bool{
	"api.github.com":                        true,
	"github.com":                            true,
	"objects.githubusercontent.com":         true,
	"github-releases.githubusercontent.com": true,
	"release-assets.githubusercontent.com":  true,
	"codeload.github.com":                   true,
	"raw.githubusercontent.com":             true,
}

// resolveGitHubToken returns an optional GitHub token for private-repo update
// checks and downloads. Once the repository is public, an empty token is fine.
//
// It reads VLREPLAY_GITHUB_TOKEN, then GITHUB_TOKEN, then GH_TOKEN, and finally
// asks the `gh` CLI (its keyring-backed auth) as a last resort. The token is
// only ever sent in an Authorization header to the GitHub API and is never
// logged, printed, or passed to the spawned installer.
func resolveGitHubToken(ctx context.Context) string {
	for _, env := range githubTokenEnvVars {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	ghBin, err := exec.LookPath("gh")
	if err != nil {
		return ""
	}
	tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tCtx, ghBin, "auth", "token")
	procutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// scrubTokenEnv returns env without GitHub token variables, so a spawned
// installer (and anything it starts) cannot read the updater's credentials.
// Environment variable names are case-insensitive on Windows.
func scrubTokenEnv(env []string) []string {
	if len(env) == 0 {
		return env
	}
	clean := make([]string, 0, len(env))
	for _, entry := range env {
		name := entry
		if i := strings.IndexByte(entry, '='); i >= 0 {
			name = entry[:i]
		}
		if isTokenEnvName(name) {
			continue
		}
		clean = append(clean, entry)
	}
	return clean
}

func isTokenEnvName(name string) bool {
	for _, tokenEnv := range githubTokenEnvVars {
		if strings.EqualFold(name, tokenEnv) {
			return true
		}
	}
	return false
}

func cleanVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func userAgent(version string) string {
	return userAgentPrefix + cleanVersion(version)
}

// statusRetryAnonymously reports the statuses where a token may be stale,
// revoked, or not allowed to see a now-public repository, so the request is
// retried without it. 403 is included because GitHub answers 403 for tokens
// that lack access; the anonymous retry then either works or surfaces the real
// error.
func statusRetryAnonymously(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusNotFound
}

// statusAuthRequired reports the statuses that mean the repository is still
// private even for an anonymous request.
func statusAuthRequired(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusNotFound
}

// validateGitHubURL accepts only HTTPS URLs on GitHub hosts. Release asset
// URLs and their redirects are attacker-controlled data from the GitHub API
// response, so the updater refuses to follow them anywhere else. allowLoopback
// exists for the tests, which serve assets from an httptest server.
func validateGitHubURL(raw string, allowLoopback bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid download URL %q: %w", raw, err)
	}
	if u.Host == "" {
		return fmt.Errorf("download URL %q has no host", raw)
	}
	host := strings.ToLower(u.Hostname())
	if isLoopbackHost(host) && allowLoopback {
		return nil
	}
	if u.Scheme != "https" {
		return fmt.Errorf("refusing a non-HTTPS download URL %q", raw)
	}
	if githubDownloadHosts[host] || strings.HasSuffix(host, ".githubusercontent.com") {
		return nil
	}
	return fmt.Errorf("refusing to download from untrusted host %q", host)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
		return true
	default:
		return false
	}
}

// redirectChecker builds the http.Client redirect policy: at most five hops,
// every one of them validated like the initial URL.
func redirectChecker(allowLoopback bool) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		return validateGitHubURL(req.URL.String(), allowLoopback)
	}
}

func newAPIClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: redirectChecker(false)}
}

func newDownloadClient(allowLoopback bool) *http.Client {
	return &http.Client{Timeout: downloadTimeout, CheckRedirect: redirectChecker(allowLoopback)}
}

func doGet(ctx context.Context, client *http.Client, rawURL, agent, accept, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if agent != "" {
		req.Header.Set("User-Agent", agent)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return client.Do(req)
}

// getWithTokenRetry GETs a URL, retrying once without Authorization when the
// authenticated request is rejected. The retry is what makes the updater keep
// working for users whose token is stale after the repository becomes public.
func getWithTokenRetry(ctx context.Context, client *http.Client, rawURL, agent, accept, token string) (*http.Response, error) {
	resp, err := doGet(ctx, client, rawURL, agent, accept, token)
	if err != nil {
		return nil, err
	}
	if token == "" || !statusRetryAnonymously(resp.StatusCode) {
		return resp, nil
	}
	resp.Body.Close()
	return doGet(ctx, client, rawURL, agent, accept, "")
}

// openAsset opens a release asset. With a token it first asks the GitHub API
// asset URL (needed for private repositories) and falls back to the public
// browser download URL, and without a token it uses the browser URL directly.
// Callers validate the URLs beforehand and must close the body.
func openAsset(ctx context.Context, client *http.Client, browserURL, apiURL, token, agent, apiAccept string, allowLoopback bool) (*http.Response, error) {
	apiURL = strings.TrimSpace(apiURL)
	if token != "" && apiURL != "" {
		if err := validateGitHubURL(apiURL, allowLoopback); err != nil {
			return nil, err
		}
		resp, err := doGet(ctx, client, apiURL, agent, apiAccept, token)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		code := resp.StatusCode
		resp.Body.Close()
		if !statusRetryAnonymously(code) {
			return nil, fmt.Errorf("asset download http %d", code)
		}
	}
	browserURL = strings.TrimSpace(browserURL)
	if browserURL == "" {
		return nil, errors.New("release asset has no browser download URL")
	}
	if err := validateGitHubURL(browserURL, allowLoopback); err != nil {
		return nil, err
	}
	resp, err := doGet(ctx, client, browserURL, agent, "", "")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	code := resp.StatusCode
	resp.Body.Close()
	if statusAuthRequired(code) {
		return nil, fmt.Errorf("asset download http %d (the repository may be private; set %s to a token with access)", code, strings.Join(githubTokenEnvVars, " or "))
	}
	return nil, fmt.Errorf("asset download http %d", code)
}
