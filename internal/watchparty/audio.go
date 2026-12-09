package watchparty

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// AudioChunk represents one local MP3 slice ready for Gemini Decision 1 / Embedding 2.
type AudioChunk struct {
	Index        int
	Path         string
	VODOffsetSec int
	DurationSec  int
}

// ExtractAudioChunks pulls only [startSec, startSec+durationSec] directly from Twitch HLS / YouTube
// and splits it into chunkSec MP3 slices (mono 16kHz 48kbps).
func ExtractAudioChunks(ctx context.Context, ytdlpPath, ffmpegPath, vodURL, workDir string, startSec, durationSec, chunkSec int) ([]AudioChunk, error) {
	if ytdlpPath == "" {
		ytdlpPath = "yt-dlp"
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	if chunkSec <= 0 {
		chunkSec = 60
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, err
	}

	// Resolve direct HLS / audio stream URL via yt-dlp -g (fast, no full download).
	cmdURL := exec.CommandContext(ctx, ytdlpPath,
		"--no-update", "--quiet", "--no-warnings",
		"-f", "audio_only/bestaudio", "-g", vodURL,
	)
	urlBytes, err := cmdURL.Output()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp -g failed: %w", err)
	}
	streamURL := strings.TrimSpace(strings.Split(string(urlBytes), "\n")[0])
	if streamURL == "" {
		return nil, fmt.Errorf("empty audio stream URL")
	}

	slicePath := filepath.Join(workDir, "slice.mp3")
	cmdFF := exec.CommandContext(ctx, ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", formatHHMMSS(startSec),
		"-t", formatHHMMSS(durationSec),
		"-i", streamURL,
		"-vn", "-ac", "1", "-ar", "16000", "-b:a", "48k",
		slicePath,
	)
	if out, err := cmdFF.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg slice failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	chunkDir := filepath.Join(workDir, "chunks")
	_ = os.RemoveAll(chunkDir)
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		return nil, err
	}
	pattern := filepath.Join(chunkDir, "chunk_%04d.mp3")
	cmdSplit := exec.CommandContext(ctx, ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", slicePath,
		"-f", "segment", "-segment_time", strconv.Itoa(chunkSec),
		"-c", "copy", pattern,
	)
	if out, err := cmdSplit.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg split failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	entries, err := os.ReadDir(chunkDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".mp3") {
			info, err := e.Info()
			if err == nil && info.Size() > 8000 { // ignore tiny trailing fragments
				names = append(names, e.Name())
			}
		}
	}
	sort.Strings(names)

	chunks := make([]AudioChunk, 0, len(names))
	for i, name := range names {
		chunks = append(chunks, AudioChunk{
			Index:        i,
			Path:         filepath.Join(chunkDir, name),
			VODOffsetSec: startSec + i*chunkSec,
			DurationSec:  chunkSec,
		})
	}
	return chunks, nil
}

func formatHHMMSS(sec int) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
}
