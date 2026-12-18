package decision2

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the Gemini Decisions API root.
	DefaultBaseURL = "https://generativelanguage.googleapis.com/v1beta"
	// DefaultModel is the Decision 2 model used for HUD reads.
	DefaultModel = "gemini-decision-2"
	// DefaultTimeout matches RoundSeek's 20-second HTTP timeout.
	DefaultTimeout = 20 * time.Second
	// DefaultImageResolution is the default image detail passed to the API.
	DefaultImageResolution = "medium"
	// DefaultMaxAttempts bounds retries for retryable failures.
	DefaultMaxAttempts = 3
	// DefaultRetryBaseDelay is the first exponential backoff step.
	DefaultRetryBaseDelay = 400 * time.Millisecond

	maxResponseBytes  = 8 << 20
	maxErrorBodyRunes = 512
)

// Client calls POST {BaseURL}/decisions with the Gemini Decisions API.
// It is safe for concurrent use when its exported configuration is not mutated.
type Client struct {
	BaseURL         string
	Model           string
	ImageResolution string
	HTTPClient      *http.Client
	// MaxAttempts bounds calls per EvaluateHUD; zero uses DefaultMaxAttempts.
	MaxAttempts int
	// RetryBaseDelay is the first exponential backoff step; zero uses DefaultRetryBaseDelay.
	RetryBaseDelay time.Duration

	apiKey string
}

// NewClient returns a Decision 2 client with RoundSeek's defaults.
func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL:         DefaultBaseURL,
		Model:           DefaultModel,
		ImageResolution: DefaultImageResolution,
		HTTPClient:      &http.Client{Timeout: DefaultTimeout},
		MaxAttempts:     DefaultMaxAttempts,
		RetryBaseDelay:  DefaultRetryBaseDelay,
		apiKey:          apiKey,
	}
}

// APIKeyFromEnv returns GEMINI_API_KEY, falling back to GOOGLE_API_KEY.
// It only reads environment variables and never logs the returned value.
func APIKeyFromEnv() string {
	if key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_API_KEY"))
}

type decisionsRequest struct {
	Model     string              `json:"model"`
	Input     []inputItem         `json:"input"`
	Questions map[string]Question `json:"questions"`
}

type inputItem struct {
	Type       string `json:"type"`
	Text       string `json:"text,omitempty"`
	Data       string `json:"data,omitempty"`
	MimeType   string `json:"mime_type,omitempty"`
	Resolution string `json:"resolution,omitempty"`
}

// EvaluateHUD sends one HUD image and returns the parsed Decision 2 answers.
func (c *Client) EvaluateHUD(ctx context.Context, imageBytes []byte, mimeType string, timestampSec float64) (FrameDecision, error) {
	if c == nil {
		return FrameDecision{}, errors.New("decision2: nil client")
	}
	apiKey := strings.TrimSpace(c.apiKey)
	if apiKey == "" {
		return FrameDecision{}, errors.New("decision2: API key is not configured")
	}
	if len(imageBytes) == 0 {
		return FrameDecision{}, errors.New("decision2: image bytes are empty")
	}
	if mimeType == "" {
		mimeType = "image/jpeg"
	}
	resolution := c.ImageResolution
	if resolution == "" {
		resolution = DefaultImageResolution
	}
	if resolution != "low" && resolution != "medium" && resolution != "high" {
		return FrameDecision{}, fmt.Errorf("decision2: invalid image resolution %q (want low, medium, or high)", resolution)
	}
	baseURL := strings.TrimSpace(c.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	model := strings.TrimSpace(c.Model)
	if model == "" {
		model = DefaultModel
	}

	payload := decisionsRequest{
		Model: model,
		Input: []inputItem{
			{
				Type: "text",
				Text: fmt.Sprintf(
					"Cropped top-center HUD region from a VALORANT esports YouTube VOD at timestamp %.1fs. "+
						"Focus strictly on the scoreboard numbers, central timer digits/spike icon, and round phase indicators.",
					timestampSec,
				),
			},
			{
				Type:       "image",
				Data:       base64.StdEncoding.EncodeToString(imageBytes),
				MimeType:   mimeType,
				Resolution: resolution,
			},
		},
		Questions: BuildValorantQuestions(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return FrameDecision{}, fmt.Errorf("decision2: encode request: %w", err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/decisions"
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: DefaultTimeout}
	}
	attempts := c.MaxAttempts
	if attempts <= 0 {
		attempts = DefaultMaxAttempts
	}
	baseDelay := c.RetryBaseDelay
	if baseDelay <= 0 {
		baseDelay = DefaultRetryBaseDelay
	}

	started := time.Now()
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return FrameDecision{}, fmt.Errorf("decision2: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return FrameDecision{}, fmt.Errorf("decision2: build request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", apiKey)

		resp, doErr := httpClient.Do(req)
		if doErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return FrameDecision{}, fmt.Errorf("decision2: request: %w", ctxErr)
			}
			lastErr = fmt.Errorf("request: %w", doErr)
			if attempt == attempts {
				break
			}
			if err := waitRetry(ctx, baseDelay<<(attempt-1)); err != nil {
				return FrameDecision{}, fmt.Errorf("decision2: retry wait: %w", err)
			}
			continue
		}

		raw, readErr := readResponseBody(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return FrameDecision{}, fmt.Errorf("decision2: read response: %w", ctxErr)
			}
			lastErr = fmt.Errorf("read response: %w", readErr)
			if attempt == attempts {
				break
			}
			if err := waitRetry(ctx, baseDelay<<(attempt-1)); err != nil {
				return FrameDecision{}, fmt.Errorf("decision2: retry wait: %w", err)
			}
			continue
		}

		if isRetryableStatus(resp.StatusCode) {
			lastErr = errors.New(statusDetail(resp.StatusCode, raw, apiKey))
			if attempt == attempts {
				break
			}
			if err := waitRetry(ctx, baseDelay<<(attempt-1)); err != nil {
				return FrameDecision{}, fmt.Errorf("decision2: retry wait: %w", err)
			}
			continue
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			return FrameDecision{}, fmt.Errorf("decision2: decisions API: %s", statusDetail(resp.StatusCode, raw, apiKey))
		}

		decision, err := parseDecisionResponse(raw, timestampSec)
		if err != nil {
			lastErr = fmt.Errorf("decode response: %w", err)
			if attempt == attempts {
				break
			}
			if err := waitRetry(ctx, baseDelay<<(attempt-1)); err != nil {
				return FrameDecision{}, fmt.Errorf("decision2: retry wait: %w", err)
			}
			continue
		}
		decision.LatencyMs = roundTo(time.Since(started).Seconds()*1000, 1)
		return decision, nil
	}
	return FrameDecision{}, fmt.Errorf("decision2: decisions API failed after %d attempt(s): %w", attempts, lastErr)
}

func readResponseBody(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	return raw, nil
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

// statusDetail formats an HTTP error body without ever echoing the API key.
func statusDetail(code int, body []byte, apiKey string) string {
	msg := strings.Join(strings.Fields(string(body)), " ")
	if apiKey != "" {
		msg = strings.ReplaceAll(msg, apiKey, "[redacted]")
	}
	if runes := []rune(msg); len(runes) > maxErrorBodyRunes {
		msg = string(runes[:maxErrorBodyRunes]) + "..."
	}
	if msg == "" {
		return fmt.Sprintf("HTTP %d", code)
	}
	return fmt.Sprintf("HTTP %d: %s", code, msg)
}

func waitRetry(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
