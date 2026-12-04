package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedStaticCacheValidators(t *testing.T) {
	mux := NewMux(nil, nil, nil, nil, nil, "")

	req := httptest.NewRequest(http.MethodGet, "/vlreplay.wasm", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /vlreplay.wasm = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("embedded WASM response has no ETag")
	}
	// The asset names carry no content hash, so the response must revalidate:
	// an immutable year kept the previous build's WASM (and app.js) alive after
	// an update.
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("embedded WASM Cache-Control = %q, want no-cache", cc)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/wasm" {
		t.Fatalf("embedded WASM Content-Type = %q, want application/wasm", ct)
	}

	// Revalidation: a matching If-None-Match must be a body-less 304.
	req304 := httptest.NewRequest(http.MethodGet, "/vlreplay.wasm", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	mux.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("304 response has %d body bytes", rec304.Body.Len())
	}

	// Compression: the same asset should be gzip-encoded when accepted.
	reqGzip := httptest.NewRequest(http.MethodGet, "/vlreplay.wasm", nil)
	reqGzip.Header.Set("Accept-Encoding", "gzip")
	recGzip := httptest.NewRecorder()
	mux.ServeHTTP(recGzip, reqGzip)
	if recGzip.Code != http.StatusOK {
		t.Fatalf("gzip GET = %d, want 200", recGzip.Code)
	}
	if enc := recGzip.Header().Get("Content-Encoding"); enc != "gzip" {
		t.Fatalf("gzip Content-Encoding = %q", enc)
	}
	if recGzip.Body.Len() >= rec.Body.Len() {
		t.Fatalf("gzip body %d is not smaller than raw %d", recGzip.Body.Len(), rec.Body.Len())
	}

	// The HTML shell is revalidated, not immutable.
	reqIndex := httptest.NewRequest(http.MethodGet, "/", nil)
	recIndex := httptest.NewRecorder()
	mux.ServeHTTP(recIndex, reqIndex)
	if cc := recIndex.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("index Cache-Control = %q, want no-cache", cc)
	}
	if ct := recIndex.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index Content-Type = %q", ct)
	}
}

// TestEmbeddedScriptRevalidates checks the other unhashed asset the shell loads:
// app.js must revalidate too, or an update served the previous build's script
// against the new WASM.
func TestEmbeddedScriptRevalidates(t *testing.T) {
	mux := NewMux(nil, nil, nil, nil, nil, "")
	req := httptest.NewRequest(http.MethodGet, "/app.js", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app.js = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("app.js Cache-Control = %q, want no-cache", cc)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("app.js has no ETag to revalidate with")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/app.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	mux.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET /app.js = %d, want 304", rec304.Code)
	}
}
