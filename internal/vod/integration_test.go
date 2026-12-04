package vod

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sitne/vlreplay/internal/videoexport"
)

// TestExtractFramesRealVOD is the opt-in end-to-end check: it runs the real
// yt-dlp and ffmpeg against a real VOD. It is gated on an environment variable
// because CI must never contact a VOD host (and the repository has no fixture
// video), so it only runs when someone asks for it:
//
//	VLREPLAY_VOD_TEST_URL="https://www.youtube.com/watch?v=…" \
//	  go test ./internal/vod/ -run TestExtractFramesRealVOD -v
//
// The test deliberately samples the first seconds, at 1 fps, into a temp
// directory: small enough to be useful as a smoke test, well inside every
// budget.
func TestExtractFramesRealVOD(t *testing.T) {
	target := strings.TrimSpace(os.Getenv("VLREPLAY_VOD_TEST_URL"))
	if target == "" {
		t.Skip("set VLREPLAY_VOD_TEST_URL to a YouTube/Twitch VOD URL to run the real extraction test")
	}
	tools := Tools{}
	if path, err := exec.LookPath(toolYTDLP); err == nil {
		tools.YTDLP = path
	} else {
		t.Skip("yt-dlp is not on PATH")
	}
	if path := videoexport.FindFFmpeg(); path != "" {
		tools.FFmpeg = path
	} else {
		t.Skip("ffmpeg is not on PATH")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	res, err := ExtractFrames(ctx, ExtractOptions{
		URL:      target,
		StartSec: 0,
		EndSec:   4,
		FPS:      1,
		OutDir:   t.TempDir(),
		Tools:    tools,
		Warn:     func(message string) { t.Logf("warning: %s", message) },
		Progress: func(stage Stage, fraction float64) {
			t.Logf("%s %.0f%%", stage, fraction*100)
		},
	})
	if err != nil {
		t.Fatalf("ExtractFrames(%s): %v", target, err)
	}
	t.Logf("encoder=%s actual-start=%.3fs elapsed=%s", res.Encoder, res.ActualStartSec, res.Elapsed)
	if res.Encoder != EncoderCopy && res.Encoder != EncoderNVENC && res.Encoder != EncoderCPU {
		t.Errorf("result encoder = %q, want a strategy auto can land on", res.Encoder)
	}
	if res.Frames < 1 || len(res.Files) != res.Frames {
		t.Fatalf("expected frames, got %+v", res)
	}
	for _, file := range res.Files {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatalf("stat %s: %v", file, err)
		}
		if info.Size() == 0 {
			t.Errorf("%s is empty", file)
		}
	}
}
