package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestWriteJSONWritesThePayload pins the normal path: one JSON document with the
// requested status and content type.
func TestWriteJSONWritesThePayload(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusCreated, map[string]string{"id": "abc"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var decoded map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, rec.Body.String())
	}
	if decoded["id"] != "abc" {
		t.Fatalf("body = %v", decoded)
	}
}

// TestWriteJSONReportsAnEncodingFailure pins the failure path: an unencodable
// value used to send the status first and then fail silently, which left a 200
// with an empty body.
func TestWriteJSONReportsAnEncodingFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"bad": make(chan int)})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if rec.Body.Len() == 0 {
		t.Fatal("the failure response has no body")
	}
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("the failure body is not JSON: %q", rec.Body.String())
	}
}
