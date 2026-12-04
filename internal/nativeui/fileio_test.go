package nativeui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/config"
)

// TestReadFileWithProgressAndBanner verifies that file access emits accessing
// and reading stages with accurate byte counts, enforces size limits, and
// renders the progress banner cleanly across every stage.
func TestReadFileWithProgressAndBanner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nas_match.vrf")
	payload := make([]byte, 600*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var stages []string
	var lastRead, lastTotal int64
	got, err := readFileWithProgress(path, 1024*1024, "1MB 上限を超えています", func(stage string, readBytes, totalBytes int64) {
		if len(stages) == 0 || stages[len(stages)-1] != stage {
			stages = append(stages, stage)
		}
		lastRead, lastTotal = readBytes, totalBytes
	})
	if err != nil {
		t.Fatalf("readFileWithProgress: %v", err)
	}
	if len(got) != len(payload) || lastRead != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("read=%d last=(%d/%d) want %d", len(got), lastRead, lastTotal, len(payload))
	}
	if strings.Join(stages, ",") != "accessing,reading" {
		t.Fatalf("stages = %v, want [accessing reading]", stages)
	}

	// Size limit must fail closed.
	if _, err := readFileWithProgress(path, 100*1024, "100KB 上限を超えています", nil); err == nil {
		t.Fatal("expected size limit error")
	}

	// Render the library screen across all 3 fileIO stages without panicking.
	a := New(config.Paths{DataDir: t.TempDir()})
	tt := ui.NewTester(a.View, 1280, 720)
	for _, st := range []fileIOState{
		{active: true, filename: "nas_match.vrf", stage: "accessing", totalBytes: -1, index: 1, totalFiles: 2},
		{active: true, filename: "nas_match.vrf", stage: "reading", readBytes: 18 << 20, totalBytes: 54 << 20, index: 1, totalFiles: 2},
		{active: true, filename: "nas_match.vrf", stage: "importing", readBytes: 54 << 20, totalBytes: 54 << 20, index: 1, totalFiles: 2},
	} {
		a.fileIO = st
		txt := fileIOStatusText(st)
		if !strings.Contains(txt, "nas_match.vrf") || !strings.Contains(txt, "[1/2]") {
			t.Errorf("fileIOStatusText(%+v) = %q", st, txt)
		}
		tt.Frame()
	}
}
