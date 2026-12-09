package watchparty

import "time"

// Channel defines a curated coach/analyst watch-party channel.
type Channel struct {
	Name     string `json:"name"`
	Platform string `json:"platform"` // "twitch" | "youtube"
	URL      string `json:"url"`
	Language string `json:"language"` // "en" | "ja" | "ko"
	Role     string `json:"role"`     // "coach" | "ex-pro" | "analyst"
}

// MatchQuery describes a VCT / tournament match to discover watch parties for.
type MatchQuery struct {
	MatchID       string    `json:"match_id"`
	TeamA         string    `json:"team_a"`
	TeamB         string    `json:"team_b"`
	Event         string    `json:"event"`
	MapName       string    `json:"map_name,omitempty"`
	MatchStartUTC time.Time `json:"match_start_utc"`
}

// CandidateVOD is a discovered Twitch/YouTube archive that may cover the match.
type CandidateVOD struct {
	ID            string    `json:"id"`
	Platform      string    `json:"platform"`
	Channel       string    `json:"channel"`
	Language      string    `json:"language"`
	Title         string    `json:"title"`
	URL           string    `json:"url"`
	StartedAtUTC  time.Time `json:"started_at_utc,omitempty"`
	DurationSec   int       `json:"duration_sec"`
	EstOffsetSec  int       `json:"est_offset_sec"`
	MatchScore    float64   `json:"match_score"`
	SubOnly       bool      `json:"sub_only,omitempty"`
	DiscoveryMode string    `json:"discovery_mode"` // "channel_date" | "youtube_search"
}

// Segment is one indexed commentary chunk (typically 60s) linked to a match timeline.
type Segment struct {
	ID                  string    `json:"id"`
	VODOffsetSec        int       `json:"vod_offset_sec"`
	DurationSec         int       `json:"duration_sec"`
	MatchOffsetSec      int       `json:"match_offset_sec"`
	RoundNum            int       `json:"round_num,omitempty"`
	IsExtendedBreakdown bool      `json:"is_extended_breakdown,omitempty"`
	DeepLinkURL         string    `json:"deep_link_url"`
	Text                string    `json:"text,omitempty"`
	DowntimeProb        float64   `json:"downtime_prob"`
	TacticalProb        float64   `json:"tactical_prob"`
	Topic               string    `json:"topic"`
	DecisionTokens      int       `json:"decision_tokens"`
	Embedding           []float32 `json:"embedding,omitempty"`
}

// TrackIndex is a portable, team-shareable index for one watch party covering one match.
type TrackIndex struct {
	Version      int       `json:"version"`
	MatchID      string    `json:"match_id"`
	MatchLabel   string    `json:"match_label"`
	MapName      string    `json:"map_name,omitempty"`
	Streamer     string    `json:"streamer"`
	Platform     string    `json:"platform"`
	Language     string    `json:"language"`
	SourceURL    string    `json:"source_url"`
	IndexedAtUTC time.Time `json:"indexed_at_utc"`
	EmbedModel   string    `json:"embed_model"`
	EmbedDim     int       `json:"embed_dim"`
	TotalChunks  int       `json:"total_chunks"`
	KeptChunks   int       `json:"kept_chunks"`
	Segments     []Segment `json:"segments"`
}

// SearchHit represents one cross-lingual watch-party commentary search match.
type SearchHit struct {
	Track      *TrackIndex `json:"-"`
	Streamer   string      `json:"streamer"`
	Platform   string      `json:"platform"`
	Language   string      `json:"language"`
	MatchLabel string      `json:"match_label"`
	Segment    Segment     `json:"segment"`
	Similarity float64     `json:"similarity"`
}

// DefaultChannels returns high-signal coach/analyst watch-party channels.
func DefaultChannels() []Channel {
	return []Channel{
		{Name: "Sliggy", Platform: "twitch", URL: "https://www.twitch.tv/sliggytv/videos?filter=archives", Language: "en", Role: "coach"},
		{Name: "FNS", Platform: "twitch", URL: "https://www.twitch.tv/gofns/videos?filter=archives", Language: "en", Role: "ex-pro"},
		{Name: "Laz", Platform: "twitch", URL: "https://www.twitch.tv/lazvell/videos?filter=archives", Language: "ja", Role: "ex-pro"},
		{Name: "crow", Platform: "twitch", URL: "https://www.twitch.tv/crowfps/videos?filter=archives", Language: "ja", Role: "ex-pro"},
		{Name: "TMV", Platform: "youtube", URL: "https://www.youtube.com/@ThinkingMansValorant/streams", Language: "en", Role: "analyst"},
	}
}
