package spec_test

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sitne/vlreplay/internal/spec"
)

const testMetaJSON = `{
	"schema_version": "1",
	"build": "13.11.00.6022148",
	"source": "https://valorant.gs/api/v1/",
	"fetched_at": "2026-12-19T03:00:00Z"
}`

const testMapsJSON = `{
	"maps": [
		{
			"slug": "Bind",
			"display_name": "Bind",
			"uuid": "2c9d57ec-4431-9c5e-2939-8f9ef6dd5cba",
			"transform": {
				"x_multiplier": 0.000059,
				"y_multiplier": -0.000059,
				"x_add": 0.576941,
				"y_add": 0.967566
			},
			"callouts": [
				{
					"region_name": "Lamps",
					"super_region_name": "A",
					"location": [10935, 3050, 420],
					"box": {"min": [10500, 2600, 200], "max": [11400, 3500, 650]}
				}
			],
			"markers": [
				{
					"id": "tp_a_in",
					"kind": "teleporter",
					"label": "A Short Teleporter",
					"site": "A",
					"link_id": "tp_a_to_b",
					"target_id": "tp_b_out",
					"one_way": true,
					"position": [9457.5, 400, 200],
					"radius": 180
				},
				{
					"id": "tp_b_out",
					"kind": "teleporter",
					"label": "A Exit",
					"site": "B",
					"link_id": "tp_a_to_b",
					"one_way": true,
					"position": [7647, 5055.9, 200],
					"radius": 180
				}
			]
		},
		{
			"slug": "ascent",
			"display_name": "Ascent",
			"uuid": "7eaecc1b-4337-bbf6-6ab9-04b8f06b3319",
			"transform": {
				"x_multiplier": 0.00007,
				"y_multiplier": -0.00007,
				"x_add": 0.813895,
				"y_add": 0.573242
			},
			"callouts": [],
			"markers": []
		}
	]
}`

const testAgentsJSON = `{
	"agents": [
		{
			"slug": "Omen",
			"display_name": "Omen",
			"uuid": "8e253930-4c05-31dd-1b6c-968525494517",
			"role": "Controller",
			"abilities": [
				{"slot": "E", "display_name": "Dark Cover", "cost": 150, "max_charges": 2, "cooldown_sec": 30}
			]
		}
	]
}`

const testRulesJSON = `{
	"spike": {"plant_time_sec": 4, "defuse_time_sec": 7, "defuse_half_sec": 3.5, "detonate_time_sec": 45, "blast_radius": 2800, "kill_radius": 2000},
	"game": {"round_time_sec": 100, "buy_time_sec": 30, "post_round_time_sec": 7, "regulation_rounds": 24}
}`

func writeSnapshotDir(t *testing.T, omitFile string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"meta.json": testMetaJSON, "maps.json": testMapsJSON,
		"agents.json": testAgentsJSON, "rules.json": testRulesJSON,
	}
	for name, content := range files {
		if name == omitFile {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

func TestFSStoreLoadSnapshot(t *testing.T) {
	var store spec.Store = spec.NewFSStore(writeSnapshotDir(t, ""))
	snap, err := store.LoadSnapshot(context.Background())
	if err != nil {
		t.Fatalf("LoadSnapshot failed: %v", err)
	}
	if got := snap.Build(); got != spec.DefaultBuild {
		t.Fatalf("Build() = %q, want %q", got, spec.DefaultBuild)
	}
	wantTime, _ := time.Parse(time.RFC3339, "2026-12-19T03:00:00Z")
	if !snap.Meta().FetchedAt.Equal(wantTime) {
		t.Fatalf("FetchedAt = %v, want %v", snap.Meta().FetchedAt, wantTime)
	}
	bind, ok := snap.MapBySlug("  BIND ")
	if !ok || bind.DisplayName != "Bind" {
		t.Fatalf("MapBySlug(BIND) unexpected: ok=%v map=%+v", ok, bind)
	}
	omen, ok := snap.AgentBySlug("OMEN")
	if !ok || len(omen.Abilities()) != 1 {
		t.Fatalf("AgentBySlug(OMEN) unexpected: ok=%v agent=%+v", ok, omen)
	}
}

func TestCoordinateRoundTrip(t *testing.T) {
	snap, err := spec.NewFSStore(writeSnapshotDir(t, "")).LoadSnapshot(context.Background())
	if err != nil {
		t.Fatalf("LoadSnapshot failed: %v", err)
	}
	bind, _ := snap.MapBySlug("bind")
	for _, pt := range [][2]float64{{0, 0}, {10935, 3050}, {-4120.5, -6230.25}} {
		u, v := bind.Transform.WorldToUV(pt[0], pt[1])
		x, y := bind.Transform.UVToWorld(u, v)
		if math.Abs(x-pt[0]) > 1e-6 || math.Abs(y-pt[1]) > 1e-6 {
			t.Fatalf("round-trip %v -> %v,%v -> %v,%v", pt, u, v, x, y)
		}
	}
	x, y := (spec.Transform{}).UVToWorld(0.5, 0.5)
	if !math.IsNaN(x) || !math.IsNaN(y) {
		t.Fatalf("expected NaN for zero transform, got (%v, %v)", x, y)
	}
}

func TestTeleporterLinksAndImmutability(t *testing.T) {
	snap, err := spec.NewFSStore(writeSnapshotDir(t, "")).LoadSnapshot(context.Background())
	if err != nil {
		t.Fatalf("LoadSnapshot failed: %v", err)
	}
	links := snap.TeleporterLinks("bind")
	if len(links) != 1 || links[0].From.ID != "tp_a_in" || links[0].To.ID != "tp_b_out" {
		t.Fatalf("unexpected links: %+v", links)
	}
	maps := snap.Maps()
	maps[0].DisplayName = "MUTATED"
	if m, _ := snap.MapBySlug("bind"); m.DisplayName != "Bind" {
		t.Fatalf("snapshot mutated")
	}
}

func TestFSStoreMissingFilesAndMapFS(t *testing.T) {
	for _, missing := range []string{"meta.json", "maps.json", "agents.json", "rules.json"} {
		t.Run("missing_"+missing, func(t *testing.T) {
			_, err := spec.NewFSStore(writeSnapshotDir(t, missing)).LoadSnapshot(context.Background())
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("expected ErrNotExist for %s, got %v", missing, err)
			}
		})
	}
	mfs := fstest.MapFS{
		"snap/meta.json":   {Data: []byte(testMetaJSON)},
		"snap/maps.json":   {Data: []byte(testMapsJSON)},
		"snap/agents.json": {Data: []byte(testAgentsJSON)},
		"snap/rules.json":  {Data: []byte(testRulesJSON)},
	}
	if _, err := spec.NewFSStoreFromFS(mfs, "snap").LoadSnapshot(context.Background()); err != nil {
		t.Fatalf("LoadSnapshot from MapFS failed: %v", err)
	}
}
