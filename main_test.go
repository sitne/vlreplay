package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// semverPattern is the version format a release tag must have. VERSION holds
// the bare version (no "v" prefix) and the release workflow asserts that the
// pushed tag is "v" + VERSION.
var semverPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func readRepoFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return strings.TrimSpace(string(raw))
}

// TestVersionSingleSource pins the version contract: VERSION is the only
// source of truth, `appVersion` is embedded from it, and every committed
// metadata file that Windows surfaces (mygo.json → PE version resources, the
// Inno Setup fallback) carries the same value. Bumping a release means editing
// VERSION and re-committing; this test keeps the rest honest.
func TestVersionSingleSource(t *testing.T) {
	want := readRepoFile(t, "VERSION")
	if !semverPattern.MatchString(want) {
		t.Fatalf("VERSION = %q, want MAJOR.MINOR.PATCH", want)
	}
	if appVersion != want {
		t.Fatalf("appVersion = %q, want the VERSION file value %q (is the test binary built with -X main.appVersionOverride?)", appVersion, want)
	}
	if appVersionOverride != "" {
		t.Fatalf("appVersionOverride = %q, want empty in a test build", appVersionOverride)
	}
	if !strings.HasPrefix(versionString(), "vlreplay ") {
		t.Fatalf("versionString() = %q, want a line starting with %q", versionString(), "vlreplay ")
	}

	var cfg struct {
		Name       string `json:"name"`
		Slug       string `json:"slug"`
		Identifier string `json:"identifier"`
		Version    string `json:"version"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "mygo.json")), &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if cfg.Version != want {
		t.Errorf("mygo.json version = %q, want %q (mygo build stamps it into the PE version resource)", cfg.Version, want)
	}
	if cfg.Name != "vlreplay" || cfg.Slug != "vlreplay" || cfg.Identifier != "dev.sitne.vlreplay" {
		t.Errorf("mygo.json identity = %+v, want name/slug vlreplay and dev.sitne.vlreplay", cfg)
	}

	iss := readRepoFile(t, "packaging/vlreplay.iss")
	matches := regexp.MustCompile(`(?m)^\s*#define\s+AppVersion\s+"([^"]+)"`).FindStringSubmatch(iss)
	if matches == nil {
		t.Fatalf("packaging/vlreplay.iss has no #define AppVersion fallback")
	}
	if matches[1] != want {
		t.Errorf("packaging/vlreplay.iss AppVersion fallback = %q, want %q; the release workflow passes /DAppVersion so this only affects manual ISCC runs", matches[1], want)
	}
}
