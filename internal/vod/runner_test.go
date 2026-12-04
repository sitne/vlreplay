package vod

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSanitizedChildEnvDropsBrokenPathAndSetsUTF8(t *testing.T) {
	goodDir := t.TempDir()
	badDir := filepath.Join(goodDir, "untrusted-mount")
	fileEntry := filepath.Join(goodDir, "not-a-dir")
	if err := os.WriteFile(fileEntry, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	pathVal := strings.Join([]string{goodDir, badDir, fileEntry, ""}, string(os.PathListSeparator))
	base := []string{
		"FOO=bar",
		"Path=" + pathVal,
		"PYTHONUTF8=0",
	}

	got := sanitizedChildEnvWithStat(base, func(p string) (os.FileInfo, error) {
		if p == badDir {
			return nil, errors.New("untrusted mount point")
		}
		return os.Stat(p)
	})

	vals := map[string]string{}
	for _, e := range got {
		k, v, _ := strings.Cut(e, "=")
		vals[k] = v
	}
	if vals["Path"] != goodDir {
		t.Fatalf("Path = %q, want %q", vals["Path"], goodDir)
	}
	if vals["PYTHONUTF8"] != "1" {
		t.Fatalf("PYTHONUTF8 = %q, want 1", vals["PYTHONUTF8"])
	}
	if vals["PYTHONIOENCODING"] != "utf-8" {
		t.Fatalf("PYTHONIOENCODING = %q, want utf-8", vals["PYTHONIOENCODING"])
	}
	if vals["FOO"] != "bar" {
		t.Fatalf("FOO = %q, want bar", vals["FOO"])
	}
}

func TestScanLinesSplitsCRAndParsesFFmpegTime(t *testing.T) {
	input := "frame=120 fps=60 time=00:00:30.50 bitrate=4000kbits/s\rframe=240 time=00:01:00.00\n"
	var secs []float64
	scanLines(strings.NewReader(input), func(line string) {
		if sec, ok := parseFFmpegTimeSeconds(line); ok {
			secs = append(secs, sec)
		}
	})
	if len(secs) != 2 || secs[0] != 30.5 || secs[1] != 60.0 {
		t.Fatalf("parsed times = %v, want [30.5 60]", secs)
	}
}

func TestConvertTimeoutForScalesWithRange(t *testing.T) {
	if got := convertTimeoutFor(0, 60); got != minConvertTimeout {
		t.Fatalf("60s range = %v, want %v", got, minConvertTimeout)
	}
	if got := convertTimeoutFor(0, 1800); got != 32*time.Minute {
		t.Fatalf("1800s range = %v, want 32m", got)
	}
	if got := convertTimeoutFor(0, 10000); got != maxConvertTimeout {
		t.Fatalf("10000s range = %v, want %v", got, maxConvertTimeout)
	}
}

func TestConvertArgsEnableHWAccelAutoBeforeInput(t *testing.T) {
	p := pipeline{start: 0, end: 60, fps: 2, format: FormatJPEG, outDir: "/tmp"}
	args := p.convertArgs("source.mp4")
	hwIdx, inIdx := -1, -1
	for i, a := range args {
		if a == "-hwaccel" && i+1 < len(args) && args[i+1] == "auto" {
			hwIdx = i
		}
		if a == "-i" {
			inIdx = i
		}
	}
	if hwIdx < 0 || inIdx < 0 || hwIdx >= inIdx {
		t.Fatalf("expected -hwaccel auto before -i, got %v", args)
	}
}
