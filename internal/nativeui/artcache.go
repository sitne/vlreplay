package nativeui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sitne/vlreplay/internal/ingest"
)

// artCache groups the app-wide decoded bitmap and vision-mask caches so App
// stays focused on top-level orchestration rather than per-asset cache fields.
type artCache struct {
	icons             map[string]*ui.Bitmap
	iconMisses        map[string]bool
	abilityIcons      map[string]*ui.Bitmap
	abilityIconMisses map[string]bool
	roleIcons         map[string]*ui.Bitmap
	roleIconMisses    map[string]bool
	feedArt           *killFeedArt
	wallMasks         map[string]*wallMask
	wallMaskMisses    map[string]bool
}

// jobPollState groups the background ingest job polling state used by the
// library header and picker import tab.
type jobPollState struct {
	jobs            []ingest.IngestJob
	jobsSeen        map[string]string
	jobsAt          time.Time
	jobsBusy        bool
	jobsForce       bool
	jobFailuresSeen map[string]bool
}

// dialogSet groups the mutually-exclusive transient dialogs on the replay
// screen (settings, shortcuts help, player detail, and load warnings).
type dialogSet struct {
	settingsPane settingsPaneState
	help         helpState
	player       playerDetailState
	warningsOpen bool
}
