package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const MaxRIBReplayJSONBytes = 32 * 1024 * 1024 // 32 MB

var (
	ribMatchPathRe      = regexp.MustCompile(`^/matches/(\d+)(/.*)?$`)
	ribReplayDataPathRe = regexp.MustCompile(`^/api/matches/(\d+)/replay-data$`)
	errInvalidRIB       = errors.New("invalid RIB.gg match or replay-data URL")
)

// RIBURLKind distinguishes a RIB.gg match page URL from a direct replay-data API URL.
type RIBURLKind string

const (
	RIBURLMatchPage  RIBURLKind = "match_page"
	RIBURLReplayData RIBURLKind = "replay_data"
)

// ParsedRIBURL holds the validated RIB.gg URL metadata.
type ParsedRIBURL struct {
	NormalizedURL string     `json:"normalizedUrl"`
	Kind          RIBURLKind `json:"kind"`
	MatchID       string     `json:"matchId"`
	MapID         string     `json:"mapId,omitempty"`
}

// ValidateRIBURL checks that raw is a RIB.gg match page URL
// (https://rib.gg/matches/<id>/...) or a direct replay-data API URL
// (https://rib.gg/api/matches/<id>/replay-data?mapId=...). Scheme-less input
// such as "rib.gg/matches/1119/..." gets an https:// prefix for paste UX.
func ValidateRIBURL(raw string) (ParsedRIBURL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedRIBURL{}, errInvalidRIB
	}
	normalized := trimmed
	u, err := url.Parse(trimmed)
	if err != nil {
		return ParsedRIBURL{}, errInvalidRIB
	}
	if u.Scheme == "" {
		normalized = "https://" + trimmed
		u, err = url.Parse(normalized)
		if err != nil {
			return ParsedRIBURL{}, errInvalidRIB
		}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return ParsedRIBURL{}, errInvalidRIB
	}
	if u.User != nil {
		return ParsedRIBURL{}, errInvalidRIB
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "rib.gg" && host != "www.rib.gg" {
		return ParsedRIBURL{}, errInvalidRIB
	}

	if m := ribReplayDataPathRe.FindStringSubmatch(u.Path); m != nil {
		mapID := strings.TrimSpace(u.Query().Get("mapId"))
		if mapID == "" {
			return ParsedRIBURL{}, fmt.Errorf("%w: missing mapId query parameter", errInvalidRIB)
		}
		return ParsedRIBURL{
			NormalizedURL: u.String(),
			Kind:          RIBURLReplayData,
			MatchID:       m[1],
			MapID:         mapID,
		}, nil
	}
	if m := ribMatchPathRe.FindStringSubmatch(u.Path); m != nil {
		return ParsedRIBURL{
			NormalizedURL: u.String(),
			Kind:          RIBURLMatchPage,
			MatchID:       m[1],
		}, nil
	}
	return ParsedRIBURL{}, errInvalidRIB
}

// FetchRIBReplayData downloads and structurally verifies a RIB.gg replay-data
// JSON payload (top-level {"replayData": {...}}). The caller supplies client
// (nil uses http.DefaultClient) and may pass a custom endpoint in tests.
func FetchRIBReplayData(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build RIB request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch RIB replay-data: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("RIB replay-data returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxRIBReplayJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read RIB replay-data: %w", err)
	}
	if len(raw) > MaxRIBReplayJSONBytes {
		return nil, fmt.Errorf("RIB replay-data exceeds %d byte limit", MaxRIBReplayJSONBytes)
	}
	var probe struct {
		ReplayData json.RawMessage `json:"replayData"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil || len(probe.ReplayData) == 0 || string(probe.ReplayData) == "null" {
		return nil, errors.New("RIB response does not contain a valid replayData object")
	}
	return raw, nil
}
