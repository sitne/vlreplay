package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// embeddedStaticHandler serves the viewer embedded in the binary with cache
// validators. The assets are immutable for the lifetime of the process, so the
// WASM binary is served with a strong ETag and a one-year immutable cache; the
// HTML shell stays revalidated so a new binary is picked up immediately.
//
// The WASM payload is large (about 7.6 MB), so it is gzip-compressed once, on
// first request, and reused for subsequent clients that support gzip.
type embeddedStaticHandler struct {
	fsys fs.FS

	mu    sync.Mutex
	metas map[string]*staticAsset
}

type staticAsset struct {
	etag string

	// content is the payload the validator (and the gzip copy) were derived
	// from. The embedded tree never changes at run time, but a handler over a
	// mutable fs.FS must not serve a stale validator after the bytes change, so
	// a read that differs from content recomputes both.
	content []byte

	// gz is filled on demand for compressible text-like assets.
	gz     []byte
	gzInit bool
}

func newEmbeddedStaticHandler(fsys fs.FS) http.Handler {
	return &embeddedStaticHandler{fsys: fsys, metas: map[string]*staticAsset{}}
}

func (h *embeddedStaticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	name := strings.TrimLeft(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	data, err := fs.ReadFile(h.fsys, name)
	if err != nil {
		// SPA/client-route fallback.
		name = "index.html"
		data, err = fs.ReadFile(h.fsys, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}

	meta := h.assetMeta(name, data)
	w.Header().Set("ETag", meta.etag)
	// Every embedded asset revalidates. Their names carry no content hash (the
	// shell asks for /app.js and /vlreplay.wasm), so an immutable year let a
	// browser keep the previous build's script and engine against the new HTML
	// after an update — a mismatched pair that no ETag can rescue, because the
	// browser never asked. A 304 on a revalidation is a few hundred bytes.
	w.Header().Set("Cache-Control", "no-cache")
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" &&
		etagMatches(inm, meta.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if compressibleStatic(name) && acceptsGzip(r) {
		gz := h.gzipped(name, data, meta)
		if gz != nil {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Vary", "Accept-Encoding")
			data = gz
		}
	}

	if name == "vlreplay.wasm" {
		w.Header().Set("Content-Type", "application/wasm")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (h *embeddedStaticHandler) assetMeta(name string, data []byte) *staticAsset {
	h.mu.Lock()
	defer h.mu.Unlock()
	meta := h.metas[name]
	if meta == nil {
		meta = &staticAsset{}
		h.metas[name] = meta
	}
	if meta.etag != "" && bytes.Equal(meta.content, data) {
		return meta
	}
	// The validator covers the payload, not just the path: a rebuilt WASM keeps
	// the same name, and an ETag derived from the name alone would let browsers
	// and shared caches keep the old engine under `immutable` for a year after
	// an upgrade. The name is still mixed in so identical bytes at two paths do
	// not collide under a shared cache.
	sum := sha256.New()
	_, _ = sum.Write([]byte(name))
	_, _ = sum.Write([]byte{0})
	_, _ = sum.Write(data)
	meta.etag = fmt.Sprintf(`"%s"`, hex.EncodeToString(sum.Sum(nil)[:12]))
	meta.content = data
	meta.gz, meta.gzInit = nil, false
	return meta
}

func (h *embeddedStaticHandler) gzipped(name string, data []byte, meta *staticAsset) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if meta.gzInit {
		return meta.gz
	}
	meta.gzInit = true
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return nil
	}
	if err := zw.Close(); err != nil {
		return nil
	}
	if buf.Len() >= len(data) {
		return nil
	}
	meta.gz = buf.Bytes()
	return meta.gz
}

func compressibleStatic(name string) bool {
	switch {
	case strings.HasSuffix(name, ".wasm"),
		strings.HasSuffix(name, ".js"),
		strings.HasSuffix(name, ".css"),
		strings.HasSuffix(name, ".html"),
		strings.HasSuffix(name, ".json"):
		return true
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		encoding := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if strings.EqualFold(encoding, "gzip") {
			return true
		}
	}
	return false
}

func etagMatches(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}
