package replay

// Tests for the companion-level warnings LoadExtras records: a companion that
// parses to a document nothing can be drawn from, and slides that cannot be
// resolved to a directory.

import (
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

func TestLoadExtrasUnusableCompanionsWarn(t *testing.T) {
	loaded := &library.LoadedReplay{
		AnalyticsJSON: []byte(`{}`),
		TimingJSON:    []byte(`{}`),
		SlidesJSON:    []byte(`[]`),
	}
	extras, err := LoadExtras(loaded, nil, config.Paths{})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	if extras.Analytics != nil || extras.Timing != nil || extras.Slides != nil {
		t.Errorf("extras = %+v, want every unusable companion dropped", extras)
	}
	if len(extras.Warnings) != 3 {
		t.Fatalf("warnings = %v, want 3", extras.Warnings)
	}
	joined := strings.Join(extras.Warnings, "\n")
	for _, want := range []string{
		"analytics: document has neither a map nor rounds",
		"timing: document has neither a video nor rounds",
		"slides: manifest has no entries",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings do not mention %q:\n%s", want, joined)
		}
	}
}

func TestLoadExtrasUnresolvedSlidesDirWarns(t *testing.T) {
	manifest := []byte(`[{"round":1,"file":"a.webp","title":"A"}]`)
	extras, err := LoadExtras(&library.LoadedReplay{SlidesJSON: manifest}, nil, config.Paths{})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	if len(extras.Slides) != 1 {
		t.Fatalf("slides = %+v, want one entry", extras.Slides)
	}
	if len(extras.Warnings) != 1 || !strings.Contains(extras.Warnings[0], "slide directory could not be resolved") {
		t.Errorf("warnings = %v, want one unresolved slide directory warning", extras.Warnings)
	}
}
