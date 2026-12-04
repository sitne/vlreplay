package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedWASMWebViewerServed(t *testing.T) {
	mux := NewMux(nil, nil, nil, nil, nil, "")

	// Index HTML
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "wasm_exec.js") {
		t.Fatalf("GET / body missing wasm_exec.js bootstrap")
	}

	// Astral Drift CSS
	reqCSS := httptest.NewRequest(http.MethodGet, "/styles/index.css", nil)
	recCSS := httptest.NewRecorder()
	mux.ServeHTTP(recCSS, reqCSS)
	if recCSS.Code != http.StatusOK || !strings.Contains(recCSS.Body.String(), "--bg-deep") {
		t.Fatalf("GET /styles/index.css failed: status=%d", recCSS.Code)
	}

	// WASM binary
	reqWasm := httptest.NewRequest(http.MethodGet, "/vlreplay.wasm", nil)
	recWasm := httptest.NewRecorder()
	mux.ServeHTTP(recWasm, reqWasm)
	if recWasm.Code != http.StatusOK || recWasm.Body.Len() < 100000 {
		t.Fatalf("GET /vlreplay.wasm failed: status=%d len=%d", recWasm.Code, recWasm.Body.Len())
	}

	// DNS rebinding guard on loopback: any non-loopback Host, including the
	// example.com value a test once allowlisted, must be rejected. The guard
	// covers reads as well as mutations.
	for _, host := range []string{"evil.example", "example.com"} {
		reqRebind := httptest.NewRequest(http.MethodPost, "/api/assets/sync", nil)
		reqRebind.RemoteAddr = "127.0.0.1:54321"
		reqRebind.Host = host
		reqRebind.Header.Set("Origin", "http://"+host)
		recRebind := httptest.NewRecorder()
		mux.ServeHTTP(recRebind, reqRebind)
		if recRebind.Code != http.StatusForbidden {
			t.Fatalf("DNS rebinding request Host=%q returned %d, want 403", host, recRebind.Code)
		}

		readReq := httptest.NewRequest(http.MethodGet, "/api/replays", nil)
		readReq.RemoteAddr = "127.0.0.1:54321"
		readReq.Host = host
		readRec := httptest.NewRecorder()
		mux.ServeHTTP(readRec, readReq)
		if readRec.Code != http.StatusForbidden {
			t.Fatalf("spoofed Host=%q on a read returned %d, want 403", host, readRec.Code)
		}
	}
}
