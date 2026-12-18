package scouting

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sampleAgentBundleManifest() *AgentBundleManifest {
	killerSlot := 0
	return &AgentBundleManifest{
		SchemaVersion: AgentBundleSchemaVersion,
		GeneratedAt:   "2026-12-18T12:00:00Z",
		ReplayID:      "match-lotus-001",
		MapName:       "Lotus",
		Rounds: []RoundFacts{
			{
				ReplayID:     "match-lotus-001",
				MapName:      "Lotus",
				RoundNumber:  1,
				AttackerTeam: "attacker",
				DefenderTeam: "defender",
				AttackComp:   []string{"Fade", "Omen", "Raze", "Viper", "Vyse"},
				DefenseComp:  []string{"Astra", "Breach", "Fade", "Neon", "Yoru"},
				FormationL2R: "2-1-2",
				SpikePlanted: true,
				SpikePlantMs: 54200,
				SpikeSite:    "A",
				Kills: []RoundKillFact{
					{
						TMs:         48100,
						DelaySec:    18.1,
						KillerSlot:  &killerSlot,
						KillerAgent: "Raze",
						KillerTeam:  "ATK",
						VictimSlot:  6,
						VictimAgent: "Fade",
						VictimTeam:  "DEF",
						Weapon:      "Vandal",
						Headshot:    true,
						KillerPos:   []float64{1200.5, -450.25},
						VictimPos:   []float64{1650.0, -320.0},
					},
				},
				Abilities: []RoundAbilityFact{
					{
						Name:        "Haunt",
						Category:    "recon",
						Agent:       "Fade",
						Team:        "DEF",
						SpawnMs:     32500,
						X:           1420.0,
						Y:           -210.5,
						Confidence:  0.96,
						NeedsReview: false,
					},
					{
						Name:        "Dark Cover",
						Category:    "smoke",
						Agent:       "Omen",
						Team:        "ATK",
						SpawnMs:     36000,
						X:           1510.0,
						Y:           -105.0,
						Confidence:  0.62,
						NeedsReview: true,
					},
				},
				ValidationWarnings: []string{"low-confidence smoke placement at 36000ms"},
				VODTimestampURL:    "https://example.com/vod?t=120",
				Assets: RoundBundleAssets{
					BoardPNGs:      []string{"r01/board_exec.png"},
					MinimapRawPNG:  "r01/minimap_raw.png",
					MinimapClipGIF: "r01/minimap_clip.gif",
					HUDStripPNG:    "r01/hud_strip.png",
				},
			},
			{
				ReplayID:     "match-lotus-001",
				MapName:      "Lotus",
				RoundNumber:  12,
				AttackerTeam: "attacker",
				DefenderTeam: "defender",
				AttackComp:   []string{"Fade", "Omen", "Raze", "Viper", "Vyse"},
				DefenseComp:  []string{"Astra", "Breach", "Fade", "Neon", "Yoru"},
				SpikePlanted: false,
				Kills:        []RoundKillFact{},
				Abilities:    []RoundAbilityFact{},
				Assets: RoundBundleAssets{
					BoardPNGs: []string{},
				},
			},
		},
	}
}

func TestWriteAgentBundle_ManifestRoundFactsAndPNGs(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "bundle-out")
	manifest := sampleAgentBundleManifest()
	png1 := []byte("\x89PNG\r\n\x1a\nfake-exec-board")
	png2 := []byte("\x89PNG\r\n\x1a\nfake-r12-board")

	manifestPath, err := WriteAgentBundle(outDir, manifest, map[string][]byte{
		"r01/board_exec.png": png1,
		"r12/board_post.png": png2,
	})
	if err != nil {
		t.Fatalf("WriteAgentBundle failed: %v", err)
	}
	if filepath.Base(manifestPath) != "manifest.json" {
		t.Fatalf("expected manifest.json path, got %q", manifestPath)
	}

	// Verify manifest.json round-trip JSON schema integrity.
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var gotManifest AgentBundleManifest
	if err := json.Unmarshal(rawManifest, &gotManifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if gotManifest.SchemaVersion != AgentBundleSchemaVersion {
		t.Fatalf("schemaVersion = %q, want %q", gotManifest.SchemaVersion, AgentBundleSchemaVersion)
	}
	if gotManifest.ReplayID != manifest.ReplayID || gotManifest.MapName != manifest.MapName {
		t.Fatalf("manifest header mismatch: %+v", gotManifest)
	}
	if len(gotManifest.Rounds) != 2 {
		t.Fatalf("got %d rounds, want 2", len(gotManifest.Rounds))
	}
	// Round 12 should have had r12/board_post.png attached in the written copy.
	if len(gotManifest.Rounds[1].Assets.BoardPNGs) != 1 || gotManifest.Rounds[1].Assets.BoardPNGs[0] != "r12/board_post.png" {
		t.Fatalf("expected r12 boardPngs to include r12/board_post.png, got %v", gotManifest.Rounds[1].Assets.BoardPNGs)
	}

	// Verify r01/round_facts.json round-trip matches manifest.Rounds[0] exactly.
	r01FactsPath := filepath.Join(filepath.Dir(manifestPath), "r01", "round_facts.json")
	rawR01, err := os.ReadFile(r01FactsPath)
	if err != nil {
		t.Fatalf("read r01/round_facts.json: %v", err)
	}
	var gotR01 RoundFacts
	if err := json.Unmarshal(rawR01, &gotR01); err != nil {
		t.Fatalf("unmarshal r01/round_facts.json: %v", err)
	}
	if !reflect.DeepEqual(gotR01, gotManifest.Rounds[0]) {
		t.Fatalf("r01/round_facts.json differs from manifest.Rounds[0]:\ngot:  %+v\nwant: %+v", gotR01, gotManifest.Rounds[0])
	}
	if gotR01.FormationL2R != "2-1-2" || !gotR01.SpikePlanted || gotR01.SpikeSite != "A" || gotR01.SpikePlantMs != 54200 {
		t.Fatalf("unexpected r01 spike/formation fields: %+v", gotR01)
	}
	if len(gotR01.Abilities) != 2 || gotR01.Abilities[0].Confidence != 0.96 || !gotR01.Abilities[1].NeedsReview {
		t.Fatalf("unexpected r01 abilities: %+v", gotR01.Abilities)
	}

	// Verify PNG files were written byte-for-byte.
	gotPNG1, err := os.ReadFile(filepath.Join(filepath.Dir(manifestPath), "r01", "board_exec.png"))
	if err != nil {
		t.Fatalf("read r01/board_exec.png: %v", err)
	}
	if !bytes.Equal(gotPNG1, png1) {
		t.Fatalf("r01/board_exec.png contents mismatch")
	}
	gotPNG2, err := os.ReadFile(filepath.Join(filepath.Dir(manifestPath), "r12", "board_post.png"))
	if err != nil {
		t.Fatalf("read r12/board_post.png: %v", err)
	}
	if !bytes.Equal(gotPNG2, png2) {
		t.Fatalf("r12/board_post.png contents mismatch")
	}
}

func TestWriteAgentBundle_DefaultsSchemaVersionAndGeneratedAt(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "defaults")
	manifest := &AgentBundleManifest{
		ReplayID: "r-defaults",
		MapName:  "Ascent",
		Rounds: []RoundFacts{
			{RoundNumber: 1},
		},
	}
	manifestPath, err := WriteAgentBundle(outDir, manifest, nil)
	if err != nil {
		t.Fatalf("WriteAgentBundle failed: %v", err)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var got AgentBundleManifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if got.SchemaVersion != AgentBundleSchemaVersion {
		t.Fatalf("schemaVersion = %q, want %q", got.SchemaVersion, AgentBundleSchemaVersion)
	}
	if got.GeneratedAt == "" {
		t.Fatalf("expected non-empty generatedAt")
	}
	if got.Rounds[0].ReplayID != "r-defaults" || got.Rounds[0].MapName != "Ascent" {
		t.Fatalf("expected round to inherit replayId/mapName, got %+v", got.Rounds[0])
	}
}

func TestWriteAgentBundle_RejectsPathTraversalAndBadKeys(t *testing.T) {
	badKeys := []string{
		"../escape.png",
		"r01/../../escape.png",
		"r01/../r02/board.png",
		"/etc/passwd.png",
		`C:\Windows\evil.png`,
		"r01/nested/board.png",
		"r01/board.jpg",
		"r01/.hidden.png",
		"notround/board.png",
		"r00/board.png",
		"",
		"board_only.png",
	}
	for _, key := range badKeys {
		t.Run("png_key_"+key, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "bundle")
			manifest := &AgentBundleManifest{
				SchemaVersion: AgentBundleSchemaVersion,
				ReplayID:      "sec-test",
				MapName:       "Bind",
				Rounds:        []RoundFacts{{RoundNumber: 1}},
			}
			_, err := WriteAgentBundle(outDir, manifest, map[string][]byte{
				key: []byte("png"),
			})
			if err == nil {
				t.Fatalf("expected error for unsafe boardPNGs key %q, got nil", key)
			}
			// Fail-closed: manifest.json must not have been written.
			if _, statErr := os.Stat(filepath.Join(outDir, "manifest.json")); statErr == nil {
				t.Fatalf("manifest.json should not be written when boardPNGs key %q is rejected", key)
			}
		})
	}
}

func TestWriteAgentBundle_RejectsAssetPathTraversal(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "asset-sec")
	manifest := &AgentBundleManifest{
		SchemaVersion: AgentBundleSchemaVersion,
		ReplayID:      "sec-asset",
		MapName:       "Haven",
		Rounds: []RoundFacts{
			{
				RoundNumber: 1,
				Assets: RoundBundleAssets{
					MinimapRawPNG: "../secret.png",
				},
			},
		},
	}
	_, err := WriteAgentBundle(outDir, manifest, nil)
	if err == nil {
		t.Fatalf("expected error for traversing minimapRawPng, got nil")
	}
	if !strings.Contains(err.Error(), "minimapRawPng") {
		t.Fatalf("expected error to mention minimapRawPng, got %v", err)
	}
}

func TestWriteAgentBundle_RejectsInvalidManifest(t *testing.T) {
	tmp := t.TempDir()

	if _, err := WriteAgentBundle("", &AgentBundleManifest{}, nil); err == nil {
		t.Fatalf("expected error for empty outDir")
	}
	if _, err := WriteAgentBundle(tmp, nil, nil); err == nil {
		t.Fatalf("expected error for nil manifest")
	}
	if _, err := WriteAgentBundle(tmp, &AgentBundleManifest{SchemaVersion: "wrong/v99"}, nil); err == nil {
		t.Fatalf("expected error for unsupported schemaVersion")
	}
	if _, err := WriteAgentBundle(tmp, &AgentBundleManifest{
		Rounds: []RoundFacts{{RoundNumber: 0}},
	}, nil); err == nil {
		t.Fatalf("expected error for roundNumber 0")
	}
	if _, err := WriteAgentBundle(tmp, &AgentBundleManifest{
		Rounds: []RoundFacts{{RoundNumber: 2}, {RoundNumber: 2}},
	}, nil); err == nil {
		t.Fatalf("expected error for duplicate roundNumber")
	}
}
