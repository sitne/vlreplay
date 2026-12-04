package vod

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
