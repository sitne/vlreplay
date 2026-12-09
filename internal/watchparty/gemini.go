package watchparty

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	DefaultDecisionModel = "gemini-decision-1"
	DefaultEmbedModel    = "gemini-embedding-2"
	DefaultEmbedDim      = 768
)

// GeminiClient calls Gemini Decision 1 and Gemini Embedding 2 via standard net/http.
type GeminiClient struct {
	APIKey     string
	HTTPClient *http.Client
	BaseURL    string
}

func NewGeminiClient(apiKey string) *GeminiClient {
	return &GeminiClient{
		APIKey:     apiKey,
		HTTPClient: &http.Client{Timeout: 90 * time.Second},
		BaseURL:    "https://generativelanguage.googleapis.com/v1beta",
	}
}

type AudioDecision struct {
	DowntimeProb float64
	TacticalProb float64
	Topic        string
	InputTokens  int
}

type RoundDecision struct {
	AttackStyle  string  `json:"attack_style"`
	DefenseStyle string  `json:"defense_style"`
	IsNotable    float64 `json:"is_notable"`
	InputTokens  int     `json:"input_tokens"`
}

// ClassifyAudioChunk evaluates a 60s watch-party MP3 chunk using Gemini Decision 1 (zero output tokens).
func (c *GeminiClient) ClassifyAudioChunk(ctx context.Context, mp3Bytes []byte) (AudioDecision, error) {
	b64 := base64.StdEncoding.EncodeToString(mp3Bytes)
	payload := map[string]any{
		"model": DefaultDecisionModel,
		"input": []map[string]any{
			{"type": "audio", "data": b64, "mime_type": "audio/mp3"},
		},
		"questions": map[string]any{
			"is_non_gameplay_downtime": map[string]any{
				"type":         "noul",
				"instructions": "Is this audio purely non-gameplay downtime (music, silence, map break, tech pause, ads, or completely off-topic chat with zero discussion of the VALORANT match)?",
			},
			"is_tactical_highlight": map[string]any{
				"type":         "noul",
				"instructions": "Does the streamer discuss VALORANT tactics, setups, utility usage, economy/buys, rotations, spacing, agent comps, or why a round was won or lost (even while reacting live)?",
			},
			"topic": map[string]any{
				"type":         "choice",
				"instructions": "Pick the primary VALORANT coaching topic discussed in this audio clip.",
				"criteria": map[string]string{
					"downtime":             "Break, music, silence, or completely off-topic chat.",
					"economy_buy":          "Weapon buys, eco rounds, force buys, armor, ult economy.",
					"site_execute":         "Attacking site hit, util combo, entry timing, or fake.",
					"retake_defense":       "Site defense setup, anchor play, or post-plant retake.",
					"mid_control_rotation": "Map control, mid pressure, lurks, or rotation timing.",
					"clutch_micro":         "1vX clutch, trading, spacing, peeking, or individual mistake.",
					"comp_macro_review":    "Agent composition, map pool, macro gameplan, or team tendencies.",
				},
			},
		},
	}

	raw, code, err := c.postJSON(ctx, c.BaseURL+"/decisions", payload)
	if err != nil {
		return AudioDecision{}, err
	}
	if code != 200 {
		return AudioDecision{}, fmt.Errorf("decisions API %d: %s", code, truncate(string(raw), 240))
	}

	var resp struct {
		Answers map[string]struct {
			Noul   float64 `json:"noul"`
			Choice string  `json:"choice"`
		} `json:"answers"`
		Usage struct {
			TotalInputTokens int `json:"total_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return AudioDecision{}, err
	}
	return AudioDecision{
		DowntimeProb: resp.Answers["is_non_gameplay_downtime"].Noul,
		TacticalProb: resp.Answers["is_tactical_highlight"].Noul,
		Topic:        resp.Answers["topic"].Choice,
		InputTokens:  resp.Usage.TotalInputTokens,
	}, nil
}

// ClassifyRoundVisual tags a 2D replay round using structured summary text + 2D diagram PNGs via Decision 1.
func (c *GeminiClient) ClassifyRoundVisual(ctx context.Context, summaryText string, pngImages [][]byte) (RoundDecision, error) {
	input := []map[string]any{
		{"type": "text", "text": summaryText},
	}
	for _, img := range pngImages {
		if len(img) == 0 {
			continue
		}
		input = append(input, map[string]any{
			"type":       "image",
			"data":       base64.StdEncoding.EncodeToString(img),
			"mime_type":  "image/png",
			"resolution": "low",
		})
	}

	payload := map[string]any{
		"model": DefaultDecisionModel,
		"input": input,
		"questions": map[string]any{
			"attack_style": map[string]any{
				"type":         "choice",
				"instructions": "Classify the attacking team's tactical pattern from the round summary and 2D position snapshots.",
				"criteria": map[string]string{
					"fast_rush":     "Fast 5-man or 4-man hit onto one site early in the round.",
					"split_execute": "Coordinated multi-lane split onto a site (e.g. main + mid).",
					"fake_rotate":   "Pressure or util on one site followed by rotation to another site.",
					"default_slow":  "Spread default map control followed by a late-round execute.",
					"mid_control":   "Heavy focus on taking mid control before committing to a site.",
					"eco_contact":   "Low-util contact play, eco stack, or scrappy force-buy round.",
				},
			},
			"defense_style": map[string]any{
				"type":         "choice",
				"instructions": "Classify the defending team's posture from the round summary and 2D position snapshots.",
				"criteria": map[string]string{
					"standard_spread": "Balanced site anchors and mid coverage.",
					"site_stack":      "Heavy stack (3+ defenders) committed to one site or lane.",
					"aggressive_push": "Early forward push or fight for map control.",
					"retake_setup":    "Giving up site control early to play coordinated post-plant retake.",
				},
			},
			"is_notable": map[string]any{
				"type":         "noul",
				"instructions": "Is this round tactically notable for a coach's scouting playbook (clear set play, counter-strat, Operator round, or decisive retake/clutch)?",
			},
		},
	}

	raw, code, err := c.postJSON(ctx, c.BaseURL+"/decisions", payload)
	if err != nil {
		return RoundDecision{}, err
	}
	if code != 200 {
		return RoundDecision{}, fmt.Errorf("decisions API %d: %s", code, truncate(string(raw), 240))
	}

	var resp struct {
		Answers map[string]struct {
			Noul   float64 `json:"noul"`
			Choice string  `json:"choice"`
		} `json:"answers"`
		Usage struct {
			TotalInputTokens int `json:"total_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return RoundDecision{}, err
	}
	return RoundDecision{
		AttackStyle:  resp.Answers["attack_style"].Choice,
		DefenseStyle: resp.Answers["defense_style"].Choice,
		IsNotable:    resp.Answers["is_notable"].Noul,
		InputTokens:  resp.Usage.TotalInputTokens,
	}, nil
}

// EmbedAudioChunk embeds interleaved match metadata + MP3 audio into a normalized 768d vector.
func (c *GeminiClient) EmbedAudioChunk(ctx context.Context, metaText string, mp3Bytes []byte, dim int) ([]float32, error) {
	if dim <= 0 {
		dim = DefaultEmbedDim
	}
	b64 := base64.StdEncoding.EncodeToString(mp3Bytes)
	parts := []map[string]any{}
	if metaText != "" {
		parts = append(parts, map[string]any{"text": "title: none | text: " + metaText})
	}
	parts = append(parts, map[string]any{
		"inline_data": map[string]any{"mime_type": "audio/mp3", "data": b64},
	})
	payload := map[string]any{
		"content":              map[string]any{"parts": parts},
		"outputDimensionality": dim,
	}
	return c.callEmbed(ctx, payload)
}

// EmbedRoundVisual embeds interleaved structured round summary + 2D diagram PNGs (max 6 images) into 768d.
func (c *GeminiClient) EmbedRoundVisual(ctx context.Context, summaryText string, pngImages [][]byte, dim int) ([]float32, error) {
	if dim <= 0 {
		dim = DefaultEmbedDim
	}
	parts := []map[string]any{
		{"text": "title: none | text: " + summaryText},
	}
	for i, img := range pngImages {
		if len(img) == 0 || i >= 6 {
			break
		}
		parts = append(parts, map[string]any{
			"inline_data": map[string]any{
				"mime_type": "image/png",
				"data":      base64.StdEncoding.EncodeToString(img),
			},
		})
	}
	payload := map[string]any{
		"content":              map[string]any{"parts": parts},
		"outputDimensionality": dim,
	}
	return c.callEmbed(ctx, payload)
}

// EmbedQuery embeds a Japanese or English natural-language search query into the same vector space.
func (c *GeminiClient) EmbedQuery(ctx context.Context, query string, dim int) ([]float32, error) {
	if dim <= 0 {
		dim = DefaultEmbedDim
	}
	payload := map[string]any{
		"content": map[string]any{
			"parts": []map[string]any{
				{"text": "task: search result | query: " + query},
			},
		},
		"outputDimensionality": dim,
	}
	return c.callEmbed(ctx, payload)
}

func (c *GeminiClient) callEmbed(ctx context.Context, payload any) ([]float32, error) {
	url := fmt.Sprintf("%s/models/%s:embedContent", c.BaseURL, DefaultEmbedModel)
	raw, code, err := c.postJSON(ctx, url, payload)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("embedContent %d: %s", code, truncate(string(raw), 240))
	}
	var resp struct {
		Embedding struct {
			Values []float32 `json:"values"`
		} `json:"embedding"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Embedding.Values, nil
}

func (c *GeminiClient) postJSON(ctx context.Context, url string, payload any) ([]byte, int, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return body, resp.StatusCode, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
