package decision2

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testAPIKey = "test-key-not-a-real-secret"

func testAnswers() map[string]any {
	return map[string]any{
		"is_live_match": map[string]any{"noul": 0.996, "confidence": 0.996},
		"phase":         map[string]any{"choice": "combat", "confidence": 0.91},
		"left_score":    map[string]any{"choice": "s_07", "confidence": 0.98},
		"right_score":   map[string]any{"choice": "s_05", "confidence": 0.97},
		"spike_planted": map[string]any{"noul": 0.04, "confidence": 0.96},
		"timer_min":     map[string]any{"choice": "m_1", "confidence": 0.95},
		"timer_tens":    map[string]any{"choice": "d_3", "confidence": 0.94},
		"timer_ones":    map[string]any{"choice": "d_5", "confidence": 0.92},
	}
}

func cloneAnswers(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func setAnswer(answers map[string]any, key string, fields map[string]any) {
	answers[key] = fields
}

func testResponse(t *testing.T, answers map[string]any, tokens int) []byte {
	t.Helper()
	payload := map[string]any{
		"answers": answers,
		"usage":   map[string]any{"total_input_tokens": tokens, "total_output_tokens": 0},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal test response: %v", err)
	}
	return raw
}

func parseTestResponse(t *testing.T, answers map[string]any, tokens int) FrameDecision {
	t.Helper()
	decision, err := parseDecisionResponse(testResponse(t, answers, tokens), 120.5)
	if err != nil {
		t.Fatalf("parse response: %v", err)
	}
	return decision
}

func TestNewClientDefaultsAndAPIKeyFromEnv(t *testing.T) {
	client := NewClient(testAPIKey)
	if client.BaseURL != DefaultBaseURL {
		t.Errorf("BaseURL = %q, want default", client.BaseURL)
	}
	if client.Model != DefaultModel {
		t.Errorf("Model = %q, want %q", client.Model, DefaultModel)
	}
	if client.ImageResolution != DefaultImageResolution {
		t.Errorf("ImageResolution = %q, want %q", client.ImageResolution, DefaultImageResolution)
	}
	if client.HTTPClient == nil || client.HTTPClient.Timeout != 20*time.Second {
		t.Errorf("HTTPClient timeout is not the expected 20s default")
	}
	if client.MaxAttempts != DefaultMaxAttempts || client.RetryBaseDelay != DefaultRetryBaseDelay {
		t.Errorf("retry defaults differ from DefaultMaxAttempts/DefaultRetryBaseDelay")
	}
	if client.apiKey != testAPIKey {
		t.Errorf("NewClient did not retain the supplied API key")
	}

	t.Setenv("GEMINI_API_KEY", " primary-key ")
	t.Setenv("GOOGLE_API_KEY", "fallback-key")
	if got := APIKeyFromEnv(); got != "primary-key" {
		t.Errorf("GEMINI_API_KEY should take precedence and be trimmed")
	}
	t.Setenv("GEMINI_API_KEY", "   ")
	if got := APIKeyFromEnv(); got != "fallback-key" {
		t.Errorf("blank GEMINI_API_KEY should fall back to GOOGLE_API_KEY")
	}
	t.Setenv("GOOGLE_API_KEY", "")
	if got := APIKeyFromEnv(); got != "" {
		t.Errorf("APIKeyFromEnv should return empty when neither variable is set")
	}
}

type capturedRequest struct {
	method      string
	path        string
	apiKey      string
	contentType string
	body        []byte
}

func TestEvaluateHUDRequestAndParsedDecision(t *testing.T) {
	image := []byte("fake-hud-image")
	fixture := testResponse(t, testAnswers(), 512)
	captured := make(chan capturedRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}
		captured <- capturedRequest{
			method:      r.Method,
			path:        r.URL.Path,
			apiKey:      r.Header.Get("x-goog-api-key"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		}
		time.Sleep(2 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	}))
	defer srv.Close()

	client := NewClient(testAPIKey)
	client.BaseURL = srv.URL + "/v1beta/"
	client.HTTPClient = srv.Client()
	decision, err := client.EvaluateHUD(context.Background(), image, "image/png", 123.4)
	if err != nil {
		t.Fatalf("EvaluateHUD: %v", err)
	}
	got := <-captured

	if got.method != http.MethodPost {
		t.Errorf("method = %q, want POST", got.method)
	}
	if got.path != "/v1beta/decisions" {
		t.Errorf("path = %q, want /v1beta/decisions", got.path)
	}
	if got.apiKey != testAPIKey {
		t.Errorf("x-goog-api-key header mismatch")
	}
	if got.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got.contentType)
	}

	var req struct {
		Model     string              `json:"model"`
		Input     []map[string]any    `json:"input"`
		Questions map[string]Question `json:"questions"`
	}
	if err := json.Unmarshal(got.body, &req); err != nil {
		t.Fatalf("decode request JSON: %v", err)
	}
	if req.Model != "gemini-decision-2" {
		t.Errorf("model = %q, want gemini-decision-2", req.Model)
	}
	if len(req.Input) != 2 {
		t.Fatalf("input blocks = %d, want 2 (text + image)", len(req.Input))
	}
	if req.Input[0]["type"] != "text" {
		t.Errorf("input[0].type = %v, want text", req.Input[0]["type"])
	}
	text, _ := req.Input[0]["text"].(string)
	if !strings.Contains(text, "timestamp 123.4s") || !strings.Contains(text, "Cropped top-center HUD region") {
		t.Errorf("text context does not match RoundSeek's HUD context sentence")
	}
	if _, exists := req.Input[0]["data"]; exists {
		t.Errorf("text block unexpectedly carries image data")
	}
	imageBlock := req.Input[1]
	if imageBlock["type"] != "image" {
		t.Errorf("input[1].type = %v, want image", imageBlock["type"])
	}
	if _, exists := imageBlock["text"]; exists {
		t.Errorf("image block unexpectedly carries text")
	}
	if data, _ := imageBlock["data"].(string); data != base64.StdEncoding.EncodeToString(image) {
		t.Errorf("image data is not the base64 encoding of the supplied bytes")
	}
	if imageBlock["mime_type"] != "image/png" {
		t.Errorf("mime_type = %v, want image/png", imageBlock["mime_type"])
	}
	if imageBlock["resolution"] != "medium" {
		t.Errorf("resolution = %v, want medium default", imageBlock["resolution"])
	}

	assertQuestionBatch(t, req.Questions)

	if decision.TimestampSec != 123.4 {
		t.Errorf("TimestampSec = %v, want 123.4", decision.TimestampSec)
	}
	if !decision.IsLiveMatch || decision.LiveProb != 0.996 {
		t.Errorf("live fields = (%v, %v), want (true, 0.996)", decision.IsLiveMatch, decision.LiveProb)
	}
	if decision.Phase != PhaseCombat || decision.PhaseConfidence != 0.91 {
		t.Errorf("phase fields = (%q, %v), want (combat, 0.91)", decision.Phase, decision.PhaseConfidence)
	}
	if decision.LeftScore == nil || *decision.LeftScore != 7 ||
		decision.RightScore == nil || *decision.RightScore != 5 {
		t.Fatalf("scores do not match s_07/s_05")
	}
	if total, ok := decision.TotalScore(); !ok || total != 12 {
		t.Errorf("TotalScore = (%d, %v), want (12, true)", total, ok)
	}
	if decision.ScoreConfidence() != 0.97 {
		t.Errorf("ScoreConfidence = %v, want min(0.98, 0.97) = 0.97", decision.ScoreConfidence())
	}
	if decision.LeftScoreConfidence != 0.98 || decision.RightScoreConfidence != 0.97 {
		t.Errorf("score confidences = (%v, %v), want (0.98, 0.97)",
			decision.LeftScoreConfidence, decision.RightScoreConfidence)
	}
	if decision.SpikePlanted || decision.SpikePlantedProb != 0.04 {
		t.Errorf("spike fields = (%v, %v), want (false, 0.04)", decision.SpikePlanted, decision.SpikePlantedProb)
	}
	if decision.TimerSec == nil || *decision.TimerSec != 95 || decision.TimerConfidence != 0.92 {
		t.Errorf("timer does not match 1:35 with minimal confidence 0.92")
	}
	if decision.InputTokens != 512 {
		t.Errorf("InputTokens = %d, want 512", decision.InputTokens)
	}
	if decision.CostUSD != 0.000051 {
		t.Errorf("CostUSD = %v, want 0.000051 for 512 tokens at $0.10/1M", decision.CostUSD)
	}
	if decision.LatencyMs <= 0 {
		t.Errorf("LatencyMs = %v, want a positive latency", decision.LatencyMs)
	}
}

func assertQuestionBatch(t *testing.T, questions map[string]Question) {
	t.Helper()
	wantTypes := map[string]string{
		"is_live_match": "noul",
		"phase":         "choice",
		"left_score":    "choice",
		"right_score":   "choice",
		"spike_planted": "noul",
		"timer_min":     "choice",
		"timer_tens":    "choice",
		"timer_ones":    "choice",
	}
	if len(questions) != len(wantTypes) {
		t.Errorf("question count = %d, want 8", len(questions))
	}
	for key, wantType := range wantTypes {
		question, ok := questions[key]
		if !ok {
			t.Errorf("missing question %q", key)
			continue
		}
		if question.Type != wantType {
			t.Errorf("%s type = %q, want %q", key, question.Type, wantType)
		}
		if strings.TrimSpace(question.Instructions) == "" {
			t.Errorf("%s has no instructions", key)
		}
		if len(question.Criteria) == 0 {
			t.Errorf("%s has no criteria", key)
		}
	}
	for _, key := range []string{"is_live_match", "spike_planted"} {
		for _, field := range []string{"true_description", "false_description"} {
			if strings.TrimSpace(questions[key].Criteria[field]) == "" {
				t.Errorf("%s criteria lacks %s", key, field)
			}
		}
	}
	assertCriteriaKeys(t, questions["phase"].Criteria, []string{
		"buy_phase", "combat", "post_round", "timeout_or_replay", "non_match",
	})
	for _, side := range []string{"left_score", "right_score"} {
		criteria := questions[side].Criteria
		if len(criteria) != 20 {
			t.Errorf("%s criteria count = %d, want 19 scores + unknown", side, len(criteria))
		}
		for i := 0; i <= 18; i++ {
			key := fmt.Sprintf("s_%02d", i)
			if description := criteria[key]; !strings.Contains(description, fmt.Sprintf("exactly %d.", i)) {
				t.Errorf("%s criteria %s has no explicit %d description", side, key, i)
			}
		}
		if strings.TrimSpace(criteria["unknown"]) == "" {
			t.Errorf("%s criteria lacks unknown description", side)
		}
	}
	assertCriteriaKeys(t, questions["timer_min"].Criteria, []string{"m_0", "m_1", "unknown"})
	tensKeys := []string{"unknown"}
	for i := 0; i <= 5; i++ {
		tensKeys = append(tensKeys, fmt.Sprintf("d_%d", i))
	}
	assertCriteriaKeys(t, questions["timer_tens"].Criteria, tensKeys)
	onesKeys := []string{"unknown"}
	for i := 0; i <= 9; i++ {
		onesKeys = append(onesKeys, fmt.Sprintf("d_%d", i))
	}
	assertCriteriaKeys(t, questions["timer_ones"].Criteria, onesKeys)
}

func assertCriteriaKeys(t *testing.T, criteria map[string]string, keys []string) {
	t.Helper()
	if len(criteria) != len(keys) {
		t.Errorf("criteria count = %d, want %d", len(criteria), len(keys))
	}
	for _, key := range keys {
		if strings.TrimSpace(criteria[key]) == "" {
			t.Errorf("criteria lacks a description for %q", key)
		}
	}
}

func TestEvaluateHUDResolutionModelAndDefaultMIME(t *testing.T) {
	tests := []struct {
		name           string
		resolution     string
		model          string
		mimeType       string
		wantResolution string
		wantModel      string
		wantMIME       string
	}{
		{
			name:           "low resolution with default MIME and model",
			resolution:     "low",
			mimeType:       "",
			wantResolution: "low",
			wantModel:      DefaultModel,
			wantMIME:       "image/jpeg",
		},
		{
			name:           "high resolution with custom model and MIME",
			resolution:     "high",
			model:          "custom-decision-model",
			mimeType:       "image/webp",
			wantResolution: "high",
			wantModel:      "custom-decision-model",
			wantMIME:       "image/webp",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			captured := make(chan capturedRequest, 1)
			fixture := testResponse(t, testAnswers(), 10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				captured <- capturedRequest{path: r.URL.Path, body: body}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(fixture)
			}))
			defer srv.Close()
			client := NewClient(testAPIKey)
			client.BaseURL = srv.URL
			client.HTTPClient = srv.Client()
			client.ImageResolution = tc.resolution
			client.Model = tc.model
			if _, err := client.EvaluateHUD(context.Background(), []byte("image"), tc.mimeType, 5.0); err != nil {
				t.Fatalf("EvaluateHUD: %v", err)
			}
			got := <-captured
			if got.path != "/decisions" {
				t.Errorf("path = %q, want /decisions", got.path)
			}
			var req struct {
				Model string           `json:"model"`
				Input []map[string]any `json:"input"`
			}
			if err := json.Unmarshal(got.body, &req); err != nil {
				t.Fatalf("decode request JSON: %v", err)
			}
			if req.Model != tc.wantModel {
				t.Errorf("model = %q, want %q", req.Model, tc.wantModel)
			}
			if len(req.Input) != 2 {
				t.Fatalf("input blocks = %d, want 2", len(req.Input))
			}
			if req.Input[1]["resolution"] != tc.wantResolution {
				t.Errorf("resolution = %v, want %s", req.Input[1]["resolution"], tc.wantResolution)
			}
			if req.Input[1]["mime_type"] != tc.wantMIME {
				t.Errorf("mime_type = %v, want %s", req.Input[1]["mime_type"], tc.wantMIME)
			}
		})
	}
}

func TestEvaluateHUDInputValidation(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()

	var nilClient *Client
	if _, err := nilClient.EvaluateHUD(context.Background(), []byte("image"), "image/jpeg", 1); err == nil {
		t.Error("nil client should return an error")
	}

	newTestClient := func() *Client {
		client := NewClient(testAPIKey)
		client.BaseURL = srv.URL
		client.HTTPClient = srv.Client()
		return client
	}
	tests := []struct {
		name  string
		setup func(*Client)
		image []byte
	}{
		{name: "empty API key", setup: func(c *Client) { c.apiKey = "" }, image: []byte("image")},
		{name: "whitespace API key", setup: func(c *Client) { c.apiKey = "   " }, image: []byte("image")},
		{name: "empty image", setup: func(*Client) {}, image: nil},
		{name: "unsupported resolution", setup: func(c *Client) { c.ImageResolution = "ultra_high" }, image: []byte("image")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := newTestClient()
			tc.setup(client)
			if _, err := client.EvaluateHUD(context.Background(), tc.image, "image/jpeg", 1); err == nil {
				t.Errorf("EvaluateHUD unexpectedly succeeded")
			}
		})
	}
	if calls.Load() != 0 {
		t.Errorf("validation errors triggered %d HTTP call(s), want 0", calls.Load())
	}
}

func TestEvaluateHUDRetriesRetryableStatuses(t *testing.T) {
	for _, status := range []int{429, 500, 501, 502, 503, 504} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var calls atomic.Int32
			fixture := testResponse(t, testAnswers(), 512)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					w.WriteHeader(status)
					_, _ = w.Write([]byte("temporary upstream failure"))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(fixture)
			}))
			defer srv.Close()

			client := NewClient(testAPIKey)
			client.BaseURL = srv.URL
			client.HTTPClient = srv.Client()
			client.RetryBaseDelay = time.Millisecond
			decision, err := client.EvaluateHUD(context.Background(), []byte("image"), "image/jpeg", 40.0)
			if err != nil {
				t.Fatalf("EvaluateHUD after %d: %v", status, err)
			}
			if calls.Load() != 2 {
				t.Errorf("attempts = %d, want 2 (one retry)", calls.Load())
			}
			if decision.LeftScore == nil || *decision.LeftScore != 7 || decision.InputTokens != 512 {
				t.Errorf("retry did not return the successful fixture's decision")
			}
		})
	}
}

func TestEvaluateHUDBoundedRetriesAndRedactsKey(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, "upstream failed for key %s", testAPIKey)
	}))
	defer srv.Close()
	client := NewClient(testAPIKey)
	client.BaseURL = srv.URL
	client.HTTPClient = srv.Client()
	client.RetryBaseDelay = time.Millisecond

	_, err := client.EvaluateHUD(context.Background(), []byte("image"), "image/jpeg", 1)
	if err == nil {
		t.Fatal("EvaluateHUD should fail after exhausting retries")
	}
	if calls.Load() != DefaultMaxAttempts {
		t.Errorf("attempts = %d, want %d", calls.Load(), DefaultMaxAttempts)
	}
	if !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "after 3 attempt(s)") {
		t.Errorf("error lacks bounded-retry HTTP status context: %v", err)
	}
	if strings.Contains(err.Error(), testAPIKey) {
		t.Error("returned error leaked the API key")
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("echoed API key was not redacted in the error")
	}
}

func TestEvaluateHUDDoesNotRetryClientError(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, "rejected key %s", testAPIKey)
	}))
	defer srv.Close()
	client := NewClient(testAPIKey)
	client.BaseURL = srv.URL
	client.HTTPClient = srv.Client()
	client.RetryBaseDelay = time.Millisecond

	_, err := client.EvaluateHUD(context.Background(), []byte("image"), "image/jpeg", 1)
	if err == nil {
		t.Fatal("EvaluateHUD should fail on HTTP 401")
	}
	if calls.Load() != 1 {
		t.Errorf("attempts = %d, want 1 for a non-retryable status", calls.Load())
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error lacks HTTP 401 context: %v", err)
	}
	if strings.Contains(err.Error(), testAPIKey) {
		t.Error("returned error leaked the API key")
	}
}

func TestEvaluateHUDContextCancellation(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		client := NewClient(testAPIKey)
		client.BaseURL = srv.URL
		client.HTTPClient = srv.Client()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := client.EvaluateHUD(ctx, []byte("image"), "image/jpeg", 1)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
		if calls.Load() != 0 {
			t.Errorf("HTTP calls = %d, want 0 for a pre-canceled context", calls.Load())
		}
	})

	t.Run("canceled while waiting to retry", func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			select {
			case started <- struct{}{}:
			default:
			}
		}))
		defer srv.Close()
		client := NewClient(testAPIKey)
		client.BaseURL = srv.URL
		client.HTTPClient = srv.Client()
		client.RetryBaseDelay = 2 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		result := make(chan error, 1)
		go func() {
			_, err := client.EvaluateHUD(ctx, []byte("image"), "image/jpeg", 1)
			result <- err
		}()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("request did not reach the test server")
		}
		cancel()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("EvaluateHUD did not stop during the retry backoff")
		}
		if calls.Load() != 1 {
			t.Errorf("attempts = %d, want 1", calls.Load())
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestEvaluateHUDRetriesTransportAndMalformedResponses(t *testing.T) {
	var attempts atomic.Int32
	fixture := testResponse(t, testAnswers(), 512)
	client := NewClient(testAPIKey)
	client.BaseURL = "http://decision2.invalid"
	client.RetryBaseDelay = time.Millisecond
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		switch attempts.Add(1) {
		case 1:
			return nil, errors.New("connection reset")
		case 2:
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader("{not valid JSON")),
			}, nil
		default:
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(string(fixture))),
			}, nil
		}
	})}

	decision, err := client.EvaluateHUD(context.Background(), []byte("image"), "image/jpeg", 1)
	if err != nil {
		t.Fatalf("EvaluateHUD after transient failures: %v", err)
	}
	if attempts.Load() != 3 {
		t.Errorf("attempts = %d, want 3 (transport error, bad JSON, success)", attempts.Load())
	}
	if decision.LeftScore == nil || *decision.LeftScore != 7 {
		t.Errorf("successful third response was not parsed")
	}
}

func TestParseDecisionThresholds(t *testing.T) {
	t.Run("fixture baseline and score helpers", func(t *testing.T) {
		decision := parseTestResponse(t, testAnswers(), 15)
		if !decision.IsLiveMatch || decision.LiveProb != 0.996 {
			t.Errorf("baseline live fields changed")
		}
		if total, ok := decision.TotalScore(); !ok || total != 12 {
			t.Errorf("TotalScore = (%d, %v), want (12, true)", total, ok)
		}
		if decision.ScoreConfidence() != 0.97 {
			t.Errorf("ScoreConfidence = %v, want 0.97", decision.ScoreConfidence())
		}
	})

	t.Run("live at exactly 0.5 is live", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "is_live_match", map[string]any{"noul": 0.5, "confidence": 0.5})
		decision := parseTestResponse(t, answers, 512)
		if !decision.IsLiveMatch || decision.LiveProb != 0.5 {
			t.Errorf("live boundary fields = (%v, %v), want (true, 0.5)", decision.IsLiveMatch, decision.LiveProb)
		}
		if decision.TimerSec == nil || *decision.TimerSec != 95 {
			t.Errorf("timer should still be parsed at the live boundary")
		}
	})

	t.Run("live just below 0.5 is masked", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "is_live_match", map[string]any{"noul": 0.49996, "confidence": 0.5})
		setAnswer(answers, "spike_planted", map[string]any{"noul": 0.95, "confidence": 0.9})
		decision := parseTestResponse(t, answers, 512)
		if decision.IsLiveMatch {
			t.Error("IsLiveMatch = true for raw probability below 0.5")
		}
		if decision.LiveProb != 0.5 {
			t.Errorf("LiveProb = %v, want rounded 0.5", decision.LiveProb)
		}
		if decision.Phase != PhaseNonMatch || decision.LeftScore != nil || decision.RightScore != nil {
			t.Errorf("non-live phase/score masking failed: phase=%q left=%v right=%v",
				decision.Phase, decision.LeftScore, decision.RightScore)
		}
		if decision.SpikePlanted || decision.TimerSec != nil || decision.TimerConfidence != 0 {
			t.Errorf("non-live spike/timer masking failed")
		}
		if decision.PhaseConfidence != 0.91 || decision.LeftScoreConfidence != 0.98 ||
			decision.RightScoreConfidence != 0.97 || decision.SpikePlantedProb != 0.95 {
			t.Errorf("non-live confidences/probabilities should be preserved from the answers")
		}
		if _, ok := decision.TotalScore(); ok {
			t.Error("TotalScore should be unavailable when scores are masked")
		}
	})

	t.Run("spike at exactly 0.55 is planted and suppresses timer", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "spike_planted", map[string]any{"noul": 0.55, "confidence": 0.9})
		decision := parseTestResponse(t, answers, 512)
		if !decision.IsLiveMatch || !decision.SpikePlanted || decision.SpikePlantedProb != 0.55 {
			t.Errorf("spike boundary fields = live %v planted %v prob %v",
				decision.IsLiveMatch, decision.SpikePlanted, decision.SpikePlantedProb)
		}
		if decision.TimerSec != nil || decision.TimerConfidence != 0 {
			t.Errorf("timer must be nil when the Spike is planted")
		}
		if decision.LeftScore == nil || *decision.LeftScore != 7 {
			t.Errorf("scores should remain available while planted")
		}
	})

	t.Run("spike just below 0.55 is not planted and timer survives", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "spike_planted", map[string]any{"noul": 0.54996, "confidence": 0.9})
		decision := parseTestResponse(t, answers, 512)
		if decision.SpikePlanted {
			t.Error("SpikePlanted = true for raw probability below 0.55")
		}
		if decision.SpikePlantedProb != 0.55 {
			t.Errorf("SpikePlantedProb = %v, want rounded 0.55", decision.SpikePlantedProb)
		}
		if decision.TimerSec == nil || *decision.TimerSec != 95 {
			t.Errorf("timer should be parsed when the Spike is not planted")
		}
	})
}

func TestParseDecisionTimerRules(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(map[string]any)
		wantTimer   int
		wantHasTime bool
		wantConf    float64
	}{
		{
			name:        "combat 1:40 is valid",
			mutate:      func(a map[string]any) { setTimerDigits(a, "m_1", "d_4", "d_0", 0.95, 0.94, 0.92) },
			wantTimer:   100,
			wantHasTime: true,
			wantConf:    0.92,
		},
		{
			name:        "combat 1:41 exceeds 100 seconds",
			mutate:      func(a map[string]any) { setTimerDigits(a, "m_1", "d_4", "d_1", 0.95, 0.94, 0.92) },
			wantHasTime: false,
		},
		{
			name: "buy 0:45 is valid at pistol-round maximum",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "buy_phase", "confidence": 0.9})
				setTimerDigits(a, "m_0", "d_4", "d_5", 0.9, 0.8, 0.7)
			},
			wantTimer:   45,
			wantHasTime: true,
			wantConf:    0.7,
		},
		{
			name: "buy 0:46 exceeds 45 seconds",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "buy_phase", "confidence": 0.9})
				setTimerDigits(a, "m_0", "d_4", "d_6", 0.9, 0.8, 0.7)
			},
			wantHasTime: false,
		},
		{
			name: "buy 0:00 is valid",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "buy_phase", "confidence": 0.9})
				setTimerDigits(a, "m_0", "d_0", "d_0", 0.99, 0.98, 0.97)
			},
			wantTimer:   0,
			wantHasTime: true,
			wantConf:    0.97,
		},
		{
			name:        "combat 0:00 is valid",
			mutate:      func(a map[string]any) { setTimerDigits(a, "m_0", "d_0", "d_0", 0.99, 0.98, 0.97) },
			wantTimer:   0,
			wantHasTime: true,
			wantConf:    0.97,
		},
		{
			name: "post round suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "post_round", "confidence": 0.9})
			},
			wantHasTime: false,
		},
		{
			name: "timeout or replay suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "timeout_or_replay", "confidence": 0.9})
			},
			wantHasTime: false,
		},
		{
			name: "non match phase suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "phase", map[string]any{"choice": "non_match", "confidence": 0.9})
			},
			wantHasTime: false,
		},
		{
			name: "unknown minutes digit suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "timer_min", map[string]any{"choice": "unknown", "confidence": 0.95})
			},
			wantHasTime: false,
		},
		{
			name: "unknown tens digit suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "timer_tens", map[string]any{"choice": "unknown", "confidence": 0.94})
			},
			wantHasTime: false,
		},
		{
			name: "unknown ones digit suppresses timer",
			mutate: func(a map[string]any) {
				setAnswer(a, "timer_ones", map[string]any{"choice": "unknown", "confidence": 0.92})
			},
			wantHasTime: false,
		},
		{
			name:        "out-of-domain minutes digit is unknown",
			mutate:      func(a map[string]any) { setAnswer(a, "timer_min", map[string]any{"choice": "m_2", "confidence": 0.95}) },
			wantHasTime: false,
		},
		{
			name: "out-of-domain tens digit is unknown",
			mutate: func(a map[string]any) {
				setAnswer(a, "timer_tens", map[string]any{"choice": "d_6", "confidence": 0.94})
			},
			wantHasTime: false,
		},
		{
			name: "malformed ones digit is unknown",
			mutate: func(a map[string]any) {
				setAnswer(a, "timer_ones", map[string]any{"choice": "d_x", "confidence": 0.92})
			},
			wantHasTime: false,
		},
		{
			name:        "timer confidence is the minimum digit confidence rounded to 4",
			mutate:      func(a map[string]any) { setTimerDigits(a, "m_1", "d_3", "d_5", 0.123456, 0.5, 0.9) },
			wantTimer:   95,
			wantHasTime: true,
			wantConf:    0.1235,
		},
		{
			name: "missing timer confidence defaults to zero",
			mutate: func(a map[string]any) {
				setTimerDigits(a, "m_1", "d_3", "d_5", -1, 0.5, 0.9)
				setAnswer(a, "timer_min", map[string]any{"choice": "m_1"})
			},
			wantTimer:   95,
			wantHasTime: true,
			wantConf:    0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			answers := cloneAnswers(testAnswers())
			tc.mutate(answers)
			decision := parseTestResponse(t, answers, 512)
			if tc.wantHasTime {
				if decision.TimerSec == nil || *decision.TimerSec != tc.wantTimer {
					t.Errorf("TimerSec = %v, want %d", decision.TimerSec, tc.wantTimer)
				}
			} else if decision.TimerSec != nil {
				t.Errorf("TimerSec = %d, want nil", *decision.TimerSec)
			}
			if decision.TimerConfidence != tc.wantConf {
				t.Errorf("TimerConfidence = %v, want %v", decision.TimerConfidence, tc.wantConf)
			}
		})
	}
}

func setTimerDigits(answers map[string]any, minutes, tens, ones string, minConf, tensConf, onesConf float64) {
	setAnswer(answers, "timer_min", map[string]any{"choice": minutes, "confidence": minConf})
	setAnswer(answers, "timer_tens", map[string]any{"choice": tens, "confidence": tensConf})
	setAnswer(answers, "timer_ones", map[string]any{"choice": ones, "confidence": onesConf})
}

func TestParseDecisionPhaseAndScoreChoices(t *testing.T) {
	validPhases := []string{
		PhaseBuy, PhaseCombat, PhasePostRound, PhaseTimeoutOrReplay, PhaseNonMatch,
	}
	for _, phase := range validPhases {
		t.Run("valid_phase_"+phase, func(t *testing.T) {
			answers := cloneAnswers(testAnswers())
			setAnswer(answers, "phase", map[string]any{"choice": phase, "confidence": 0.9})
			decision := parseTestResponse(t, answers, 512)
			if decision.Phase != phase {
				t.Errorf("Phase = %q, want %q", decision.Phase, phase)
			}
			if !decision.IsLiveMatch {
				t.Error("a valid phase should not change IsLiveMatch")
			}
		})
	}

	t.Run("invalid phase falls back to non_match", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "phase", map[string]any{"choice": "halftime", "confidence": 0.88})
		decision := parseTestResponse(t, answers, 512)
		if decision.Phase != PhaseNonMatch {
			t.Errorf("Phase = %q, want non_match", decision.Phase)
		}
		if decision.PhaseConfidence != 0.88 {
			t.Errorf("PhaseConfidence = %v, want raw 0.88", decision.PhaseConfidence)
		}
		if decision.TimerSec != nil {
			t.Error("invalid phase should suppress the timer")
		}
		if decision.LeftScore == nil || *decision.LeftScore != 7 {
			t.Error("scores should still parse when only the phase is invalid")
		}
	})

	t.Run("empty phase falls back to non_match", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "phase", map[string]any{"choice": "", "confidence": 0.5})
		decision := parseTestResponse(t, answers, 512)
		if decision.Phase != PhaseNonMatch {
			t.Errorf("Phase = %q, want non_match", decision.Phase)
		}
	})

	t.Run("unknown and out-of-range score choices become nil", func(t *testing.T) {
		for _, choice := range []string{"unknown", "", "s_19", "s_-1", "s_x", "s_", "x_07"} {
			answers := cloneAnswers(testAnswers())
			setAnswer(answers, "left_score", map[string]any{"choice": choice, "confidence": 0.99})
			setAnswer(answers, "right_score", map[string]any{"choice": "unknown", "confidence": 0.98})
			decision := parseTestResponse(t, answers, 512)
			if decision.LeftScore != nil || decision.RightScore != nil {
				t.Errorf("choice %q: LeftScore/RightScore = %v/%v, want nil/nil",
					choice, decision.LeftScore, decision.RightScore)
			}
			if _, ok := decision.TotalScore(); ok {
				t.Errorf("choice %q: TotalScore should be unavailable", choice)
			}
			if decision.ScoreConfidence() != 0.98 {
				t.Errorf("choice %q: ScoreConfidence = %v, want min of raw confidences 0.98",
					choice, decision.ScoreConfidence())
			}
		}
	})

	t.Run("score range endpoints and unpadded keys parse", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		setAnswer(answers, "left_score", map[string]any{"choice": "s_00", "confidence": 0.8})
		setAnswer(answers, "right_score", map[string]any{"choice": "s_18", "confidence": 0.9})
		decision := parseTestResponse(t, answers, 512)
		if decision.LeftScore == nil || *decision.LeftScore != 0 ||
			decision.RightScore == nil || *decision.RightScore != 18 {
			t.Errorf("endpoint scores = %v/%v, want 0/18", decision.LeftScore, decision.RightScore)
		}
		if total, ok := decision.TotalScore(); !ok || total != 18 {
			t.Errorf("TotalScore = (%d, %v), want (18, true)", total, ok)
		}
		if decision.ScoreConfidence() != 0.8 {
			t.Errorf("ScoreConfidence = %v, want 0.8", decision.ScoreConfidence())
		}

		answers = cloneAnswers(testAnswers())
		setAnswer(answers, "left_score", map[string]any{"choice": "s_7", "confidence": 0.8})
		decision = parseTestResponse(t, answers, 512)
		if decision.LeftScore == nil || *decision.LeftScore != 7 {
			t.Errorf("unpadded s_7 should parse as 7")
		}
	})

	t.Run("missing score answer becomes nil", func(t *testing.T) {
		answers := cloneAnswers(testAnswers())
		delete(answers, "left_score")
		decision := parseTestResponse(t, answers, 512)
		if decision.LeftScore != nil || decision.RightScore == nil || *decision.RightScore != 5 {
			t.Errorf("missing left answer was not defaulted independently")
		}
	})
}

func TestParseDecisionDefaultsAndFlexibleValues(t *testing.T) {
	t.Run("empty object defaults to non-match", func(t *testing.T) {
		decision, err := parseDecisionResponse([]byte(`{}`), 120.5)
		if err != nil {
			t.Fatalf("parse {}: %v", err)
		}
		if decision.TimestampSec != 120.5 || decision.IsLiveMatch || decision.LiveProb != 0 {
			t.Errorf("empty-response live/timestamp defaults are wrong")
		}
		if decision.Phase != PhaseNonMatch || decision.PhaseConfidence != 0 {
			t.Errorf("empty-response phase defaults are wrong")
		}
		if decision.LeftScore != nil || decision.RightScore != nil || decision.TimerSec != nil {
			t.Errorf("empty-response pointers should all be nil")
		}
		if decision.SpikePlanted || decision.SpikePlantedProb != 0 || decision.TimerConfidence != 0 {
			t.Errorf("empty-response spike/timer defaults are wrong")
		}
		if decision.InputTokens != 0 || decision.CostUSD != 0 {
			t.Errorf("empty-response usage defaults are wrong")
		}
		if _, ok := decision.TotalScore(); ok {
			t.Error("TotalScore should be unavailable for an empty response")
		}
	})

	t.Run("numeric strings and malformed fields fall back safely", func(t *testing.T) {
		raw := []byte(`{
			"answers": {
				"is_live_match": {"noul": "0.8", "confidence": "0.75"},
				"phase": {"choice": "combat", "confidence": "0.9"},
				"left_score": {"choice": "s_3", "confidence": "0.8"},
				"right_score": {"choice": "s_2", "confidence": "bad"},
				"spike_planted": {"noul": "0.1"},
				"timer_min": {"choice": "m_0", "confidence": 0.8},
				"timer_tens": {"choice": "d_5", "confidence": 0.8},
				"timer_ones": {"choice": "d_0", "confidence": 0.7}
			},
			"usage": {"total_input_tokens": "1000"}
		}`)
		decision, err := parseDecisionResponse(raw, 77.777)
		if err != nil {
			t.Fatalf("parse flexible response: %v", err)
		}
		if !decision.IsLiveMatch || decision.LiveProb != 0.8 || decision.PhaseConfidence != 0.9 {
			t.Errorf("flexible live/phase fields were not parsed")
		}
		if decision.LeftScore == nil || *decision.LeftScore != 3 ||
			decision.RightScore == nil || *decision.RightScore != 2 {
			t.Errorf("flexible scores were not parsed")
		}
		if decision.LeftScoreConfidence != 0.8 || decision.RightScoreConfidence != 0 {
			t.Errorf("malformed confidence should default to 0 without discarding other answers")
		}
		if decision.ScoreConfidence() != 0 {
			t.Errorf("ScoreConfidence = %v, want 0", decision.ScoreConfidence())
		}
		if decision.TimerSec == nil || *decision.TimerSec != 50 || decision.TimerConfidence != 0.7 {
			t.Errorf("flexible timer was not parsed: %v", decision.TimerSec)
		}
		if decision.TimestampSec != 77.78 {
			t.Errorf("TimestampSec = %v, want rounded 77.78", decision.TimestampSec)
		}
		if decision.InputTokens != 1000 || decision.CostUSD != 0.0001 {
			t.Errorf("usage = (%d tokens, %v USD), want (1000, 0.0001)",
				decision.InputTokens, decision.CostUSD)
		}
	})

	t.Run("malformed answers container and negative tokens default safely", func(t *testing.T) {
		raw := []byte(`{"answers": [], "usage": {"total_input_tokens": -5}}`)
		decision, err := parseDecisionResponse(raw, 1)
		if err != nil {
			t.Fatalf("parse malformed container: %v", err)
		}
		if decision.IsLiveMatch || decision.Phase != PhaseNonMatch || decision.InputTokens != 0 {
			t.Errorf("malformed answers/usage were not defaulted")
		}
	})

	t.Run("invalid JSON is an error", func(t *testing.T) {
		for _, raw := range []string{"", "{", "not json", "[]"} {
			if _, err := parseDecisionResponse([]byte(raw), 1); err == nil {
				t.Errorf("parseDecisionResponse(%q) succeeded, want error", raw)
			}
		}
	})
}

func TestEstimateCostUSD(t *testing.T) {
	tests := []struct {
		tokens int
		want   float64
	}{
		{tokens: 0, want: 0},
		{tokens: -10, want: 0},
		{tokens: 1, want: 0},
		{tokens: 512, want: 0.000051},
		{tokens: 1000, want: 0.0001},
		{tokens: 100_000, want: 0.01},
		{tokens: 1_000_000, want: 0.1},
		{tokens: 12_345_678, want: 1.234568},
	}
	for _, tc := range tests {
		if got := EstimateCostUSD(tc.tokens); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("EstimateCostUSD(%d) = %v, want %v", tc.tokens, got, tc.want)
		}
	}
}
