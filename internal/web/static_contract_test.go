package web

import (
	"io/fs"
	"strings"
	"testing"
)

// TestEmbeddedAppJSAPIContracts guards the contract between the checked-in
// app.js and the HTTP API. The WASM viewer is plain JavaScript, so a typo in a
// path or a response shape is not caught by the Go compiler; these assertions
// pin the three places that broke once (the replay envelope, the session
// endpoints/shape and the movement-file route).
func TestEmbeddedAppJSAPIContracts(t *testing.T) {
	raw, err := fs.ReadFile(embeddedStaticFS(), "app.js")
	if err != nil {
		t.Fatalf("read embedded app.js: %v", err)
	}
	js := string(raw)
	for _, want := range []string{
		"rawJson",                 // unwrap /api/replays/{id}
		"/api/sessions/",          // session GET/PUT route
		"movementFile.split('/')", // movement-file path construction
		"annotations",             // session note field
		"rulersByRound",           // ruler persistence
	} {
		if !strings.Contains(js, want) {
			t.Errorf("embedded app.js is missing %q (API contract drift)", want)
		}
	}
	for _, unwanted := range []string{
		"/api/replays/${encodeURIComponent(id)}/session",
		"/api/replays/${encodeURIComponent(state.replayItem.id)}/files/",
	} {
		if strings.Contains(js, unwanted) {
			t.Errorf("embedded app.js still uses the obsolete route %q", unwanted)
		}
	}
}
