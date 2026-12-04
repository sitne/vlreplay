package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidateRIBURL(t *testing.T) {
	valid := []struct {
		raw     string
		kind    RIBURLKind
		matchID string
		mapID   string
	}{
		{
			raw:     "https://rib.gg/matches/1119/loud-vs-team-vitality",
			kind:    RIBURLMatchPage,
			matchID: "1119",
		},
		{
			raw:     "rib.gg/matches/1836",
			kind:    RIBURLMatchPage,
			matchID: "1836",
		},
		{
			raw:     "https://rib.gg/api/matches/1836/replay-data?mapId=map-16cb4a30",
			kind:    RIBURLReplayData,
			matchID: "1836",
			mapID:   "map-16cb4a30",
		},
	}
	for _, tc := range valid {
		got, err := ValidateRIBURL(tc.raw)
		if err != nil {
			t.Fatalf("ValidateRIBURL(%q) error = %v", tc.raw, err)
		}
		if got.Kind != tc.kind || got.MatchID != tc.matchID || got.MapID != tc.mapID {
			t.Fatalf("ValidateRIBURL(%q) = %+v, want kind=%s match=%s map=%s", tc.raw, got, tc.kind, tc.matchID, tc.mapID)
		}
	}

	invalid := []string{
		"",
		"https://vlr.gg/12345",
		"https://rib.gg/api/matches/1836/replay-data", // missing mapId
		"https://evil-rib.gg/matches/1119",
		"javascript:alert(1)",
	}
	for _, raw := range invalid {
		if _, err := ValidateRIBURL(raw); err == nil {
			t.Errorf("ValidateRIBURL(%q) = nil, want error", raw)
		}
	}
}

func TestFetchRIBReplayData(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"replayData":{"source":"riot","map":"sunset","rounds":[]}}`))
			return
		}
		if r.URL.Path == "/bad" {
			_, _ = w.Write([]byte(`{"hello":"world"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	raw, err := FetchRIBReplayData(context.Background(), ts.Client(), ts.URL+"/ok")
	if err != nil || len(raw) == 0 {
		t.Fatalf("FetchRIBReplayData(/ok) failed: %v", err)
	}
	if _, err := FetchRIBReplayData(context.Background(), ts.Client(), ts.URL+"/bad"); err == nil {
		t.Fatal("expected error for JSON without replayData")
	}
	if _, err := FetchRIBReplayData(context.Background(), ts.Client(), ts.URL+"/404"); err == nil {
		t.Fatal("expected error for HTTP 404")
	}
}
