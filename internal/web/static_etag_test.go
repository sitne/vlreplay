package web

// Tests for the embedded static handler's cache validator (WEB-2): the ETag
// must cover the payload, not just its path. The handler used to hash the file
// name alone while serving non-HTML assets as `immutable` for a year, so a
// rebuilt vlreplay.wasm kept the same validator and browsers (and shared caches)
// never fetched the new engine after an upgrade.

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// TestEmbeddedStaticETagCoversContent serves two different payloads under one
// name and asserts the validator changes with the bytes — and that the stale
// validator no longer matches a conditional request.
func TestEmbeddedStaticETagCoversContent(t *testing.T) {
	fsys := fstest.MapFS{
		"vlreplay.wasm": &fstest.MapFile{Data: []byte("first engine build")},
	}
	h := newEmbeddedStaticHandler(fsys)
	first := getETag(t, h, "/vlreplay.wasm")

	// A rebuild changes the bytes but not the name; the next read must produce a
	// new validator instead of reusing the cached one.
	fsys["vlreplay.wasm"] = &fstest.MapFile{Data: []byte("second engine build with different bytes")}
	second := getETag(t, h, "/vlreplay.wasm")
	if second == first {
		t.Fatalf("ETag %q did not change with the content: a cached immutable response would keep the stale asset", second)
	}

	// The old ETag must be revalidated as a full response; the new one is the
	// current body's validator.
	if code := conditionalGet(t, h, "/vlreplay.wasm", first); code != http.StatusOK {
		t.Fatalf("conditional GET with the stale ETag = %d, want 200 (the browser must refetch)", code)
	}
	if code := conditionalGet(t, h, "/vlreplay.wasm", second); code != http.StatusNotModified {
		t.Fatalf("conditional GET with the current ETag = %d, want 304", code)
	}
}

// TestEmbeddedStaticETagStableForSameContent checks the per-name cache still
// works: an unchanged payload keeps one validator across requests.
func TestEmbeddedStaticETagStableForSameContent(t *testing.T) {
	fsys := fstest.MapFS{
		"app.js": &fstest.MapFile{Data: []byte("console.log('same bytes');")},
	}
	h := newEmbeddedStaticHandler(fsys)
	first := getETag(t, h, "/app.js")
	second := getETag(t, h, "/app.js")
	if first != second {
		t.Fatalf("ETag changed without a content change: %q then %q", first, second)
	}
	if code := conditionalGet(t, h, "/app.js", first); code != http.StatusNotModified {
		t.Fatalf("conditional GET with the cached ETag = %d, want 304", code)
	}
}

// TestEmbeddedStaticETagDiffersPerPath checks identical bytes at two paths do
// not share a validator, as before.
func TestEmbeddedStaticETagDiffersPerPath(t *testing.T) {
	same := []byte("same payload")
	fsys := fstest.MapFS{
		"a.js": &fstest.MapFile{Data: same},
		"b.js": &fstest.MapFile{Data: same},
	}
	h := newEmbeddedStaticHandler(fsys)
	if a, b := getETag(t, h, "/a.js"), getETag(t, h, "/b.js"); a == b {
		t.Fatalf("identical bytes at two paths share the ETag %q", a)
	}
}

// getETag performs one GET and returns the response's ETag.
func getETag(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("GET %s returned no ETag", path)
	}
	return etag
}

// conditionalGet performs a GET with If-None-Match and returns the status.
func conditionalGet(t *testing.T, h http.Handler, path, etag string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}
