package nativeui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestVODWebPlayerURL(t *testing.T) {
	raw, err := vodWebPlayerURL("BoxO-giXsSg", 21678)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Hostname() != "127.0.0.1" || u.Path != "/player" {
		t.Fatalf("player URL = %q, want a loopback /player page", raw)
	}
	if u.Query().Get("v") != "BoxO-giXsSg" || u.Query().Get("start") != "21678" {
		t.Errorf("player query = %q", u.RawQuery)
	}
}

func TestVODWebPlayerHandler(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/player?v=BoxO-giXsSg&start=21678", nil)
	rec := httptest.NewRecorder()
	handleVODWebPlayer(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"BoxO-giXsSg", "startSec = 21678", "youtube.com/iframe_api", "__vodSeek"} {
		if !strings.Contains(body, want) {
			t.Errorf("player HTML missing %q", want)
		}
	}

	bad := httptest.NewRequest(http.MethodGet, "/player?v=bad%22%3E%3Cscript%3E", nil)
	badRec := httptest.NewRecorder()
	handleVODWebPlayer(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Errorf("bad video id status = %d, want 400", badRec.Code)
	}
}
