package vrf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/replay"
)

// Real-data parity test. It is skipped unless VRF_PARITY_EXPORT and
// VRF_PARITY_BUNDLE point at a vrfkit export and the vlrr bundle produced from
// it, because both are hundreds of MB and are not checked into the repo.
//
// Setup:
//
//	VRF_PARITY_EXPORT=C:\...\cache\replays\<id>\vrfkit_export
//	VRF_PARITY_BUNDLE=C:\...\cache\replays\<id>\bundle
//	go test ./internal/vrf -run TestRealExportParity -v
func TestRealExportParity(t *testing.T) {
	exportDir := os.Getenv("VRF_PARITY_EXPORT")
	bundleDir := os.Getenv("VRF_PARITY_BUNDLE")
	if exportDir == "" || bundleDir == "" {
		t.Skip("set VRF_PARITY_EXPORT and VRF_PARITY_BUNDLE to compare against a vlrr bundle")
	}
	refRaw, err := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	if err != nil {
		t.Fatalf("read reference bundle: %v", err)
	}
	ref, err := replay.LoadVLRR(refRaw)
	if err != nil {
		t.Fatalf("load reference bundle: %v", err)
	}
	outDir := t.TempDir()
	var meta *assets.Metadata
	if assetsDir := os.Getenv("VRF_PARITY_ASSETS"); assetsDir != "" {
		m, err := assets.NewStore(config.Paths{LocalAssetsDir: assetsDir}).GetMetadata()
		if err != nil {
			t.Fatalf("load assets metadata: %v", err)
		}
		meta = m
	}
	bundle, err := BuildBundleFromExportStrict(exportDir, outDir, "parity", meta, nil)
	if err != nil {
		t.Fatalf("BuildBundleFromExportStrict: %v", err)
	}

	type track struct {
		name string
		got  int
		want int
	}
	tracks := []track{
		{"rounds", len(bundle.Rounds), len(ref.Rounds)},
		{"kills", len(bundle.Kills), len(ref.Kills)},
		{"damages", len(bundle.Damages), len(ref.Damages)},
		{"shots", len(bundle.Shots), len(ref.Shots)},
		{"hpTimeline", len(bundle.HpTimeline), len(ref.HpTimeline)},
		{"weaponTimeline", len(bundle.WeaponTimeline), len(ref.WeaponTimeline)},
		{"ammoTimeline", len(bundle.AmmoTimeline), len(ref.AmmoTimeline)},
		{"economyTimeline", len(bundle.EconomyTimeline), len(ref.EconomyTimeline)},
		{"abilities", len(bundle.Abilities), len(ref.Abilities)},
		{"groundVolumes", len(bundle.GroundVolumes), len(ref.GroundVolumes)},
		{"statusEffects", len(bundle.StatusEffects), len(ref.StatusEffects)},
		{"carrierTimeline", len(bundle.Spike.CarrierTimeline), len(ref.Spike.CarrierTimeline)},
		{"progressTimeline", len(bundle.Spike.ProgressTimeline), len(ref.Spike.ProgressTimeline)},
		{"plantedEvents", len(bundle.Spike.PlantedEvents), len(ref.Spike.PlantedEvents)},
		{"durationMs", int(bundle.DurationMs), int(ref.DurationMs)},
	}
	for _, tr := range tracks {
		t.Logf("%-18s go=%-6d vlrr=%-6d %s", tr.name, tr.got, tr.want, parityMark(tr.got, tr.want))
	}

	// Round-level fields that PR #29 claimed but did not have.
	roundDiffs := 0
	for i := 0; i < len(bundle.Rounds) && i < len(ref.Rounds); i++ {
		g, w := bundle.Rounds[i], ref.Rounds[i]
		if g.EndMs != w.EndMs || g.SideSwitch != w.SideSwitch ||
			strPtrEq(g.PlantSite, w.PlantSite) == false || !floatSliceEq(g.PlantPos, w.PlantPos) {
			roundDiffs++
			if roundDiffs <= 12 {
				t.Logf("round %d diff: endMs %d/%d sideSwitch %v/%v plantSite %v/%v plantPos %v/%v",
					i, g.EndMs, w.EndMs, g.SideSwitch, w.SideSwitch,
					derefStr(g.PlantSite), derefStr(w.PlantSite), g.PlantPos, w.PlantPos)
			}
		}
	}
	t.Logf("round field diffs: %d", roundDiffs)
	if g, w := len(bundle.Damages), len(ref.Damages); g > 0 && w > 0 {
		originGo, impactGo, vicNilGo := 0, 0, 0
		for _, d := range bundle.Damages {
			if len(d.Origin) == 3 {
				originGo++
			}
			if len(d.Impact) == 3 {
				impactGo++
			}
			if d.VictimSlot == nil {
				vicNilGo++
			}
		}
		originRef, impactRef, vicNilRef := 0, 0, 0
		for _, d := range ref.Damages {
			if len(d.Origin) == 3 {
				originRef++
			}
			if len(d.Impact) == 3 {
				impactRef++
			}
			if d.VictimSlot == nil {
				vicNilRef++
			}
		}
		t.Logf("damage origin go=%d/%d vlrr=%d/%d, impact go=%d vlrr=%d, victim-null go=%d vlrr=%d",
			originGo, g, originRef, w, impactGo, impactRef, vicNilGo, vicNilRef)
	}
	slotGo, iconGo, wallGo, trackGo := 0, 0, 0, 0
	for _, a := range bundle.Abilities {
		if a.Slot != nil {
			slotGo++
		}
		if a.IconPath != nil {
			iconGo++
		}
		wallGo += len(a.WallPoints)
		trackGo += len(a.Tracks)
	}
	slotRef, iconRef, wallRef, trackRef := 0, 0, 0, 0
	for _, a := range ref.Abilities {
		if a.Slot != nil {
			slotRef++
		}
		if a.IconPath != nil {
			iconRef++
		}
		wallRef += len(a.WallPoints)
		trackRef += len(a.Tracks)
	}
	t.Logf("ability slot go=%d vlrr=%d, icon go=%d vlrr=%d, wallPoints go=%d vlrr=%d, tracks go=%d vlrr=%d",
		slotGo, slotRef, iconGo, iconRef, wallGo, wallRef, trackGo, trackRef)

	shieldGo, deadGo := 0, 0
	for _, h := range bundle.HpTimeline {
		if h.Shield != 0 {
			shieldGo++
		}
		if !h.Alive {
			deadGo++
		}
	}
	shieldRef, deadRef := 0, 0
	for _, h := range ref.HpTimeline {
		if h.Shield != 0 {
			shieldRef++
		}
		if !h.Alive {
			deadRef++
		}
	}
	t.Logf("hp shield rows go=%d vlrr=%d, alive-false go=%d vlrr=%d", shieldGo, shieldRef, deadGo, deadRef)

	doorEvents, doorPresses := 0, 0
	for _, d := range bundle.MapDoors {
		doorEvents += len(d.Events)
		doorPresses += len(d.Presses)
	}
	refDoorEvents, refDoorPresses := 0, 0
	for _, d := range ref.MapDoors {
		refDoorEvents += len(d.Events)
		refDoorPresses += len(d.Presses)
	}
	t.Logf("mapDoors events go=%d vlrr=%d, presses go=%d vlrr=%d", doorEvents, refDoorEvents, doorPresses, refDoorPresses)

	// Hard parity assertions for the tracks this fix targets.
	for _, tr := range tracks {
		if tr.name == "damages" || tr.name == "hpTimeline" || tr.name == "weaponTimeline" ||
			tr.name == "ammoTimeline" || tr.name == "economyTimeline" || tr.name == "abilities" ||
			tr.name == "progressTimeline" || tr.name == "carrierTimeline" ||
			tr.name == "statusEffects" || tr.name == "groundVolumes" {
			if tr.got != tr.want {
				t.Errorf("%s: go=%d vlrr=%d", tr.name, tr.got, tr.want)
			}
		}
	}
	if len(bundle.Shots) == 0 {
		t.Errorf("shots empty, want %d", len(ref.Shots))
	}
	if bundle.MatchID == "" || bundle.Branch == "" {
		t.Errorf("matchId/branch not populated: %q / %q", bundle.MatchID, bundle.Branch)
	}
	_ = json.Valid
}

func parityMark(got, want int) string {
	if got == want {
		return "OK"
	}
	return "DIFF"
}

func strPtrEq(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func derefStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func floatSliceEq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
