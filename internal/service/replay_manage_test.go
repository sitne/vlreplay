package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

const importedPayload = `{"replayData":{"map":"lotus","rounds":[{"roundNum":1,"winner":"A","durationMs":1000}]}}`

// deleteTestEnv wires a service with v2t/vlrr/data roots under one temp dir.
type deleteTestEnv struct {
	svc       *ReplayService
	paths     config.Paths
	dataDir   string
	v2tDir    string
	vlrrDir   string
	titlesRaw func() []byte
}

func newDeleteTestEnv(t *testing.T) deleteTestEnv {
	t.Helper()
	tmp := t.TempDir()
	paths := config.Paths{
		DataDir:        filepath.Join(tmp, "data"),
		V2TLibraryDir:  filepath.Join(tmp, "v2t"),
		VLRRReplaysDir: filepath.Join(tmp, "vlrr"),
	}
	return deleteTestEnv{
		svc:     newTestService(t, paths, "web"),
		paths:   paths,
		dataDir: paths.DataDir,
		v2tDir:  paths.V2TLibraryDir,
		vlrrDir: paths.VLRRReplaysDir,
		titlesRaw: func() []byte {
			raw, err := os.ReadFile(filepath.Join(paths.DataDir, "replay_titles.json"))
			if err != nil {
				return nil
			}
			return raw
		},
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be removed, stat err=%v", path, err)
	}
}

func TestDeleteImportedReplayRemovesSessionAndTitle(t *testing.T) {
	env := newDeleteTestEnv(t)
	id := "match.v1-abcdef01"
	importedPath := filepath.Join(env.dataDir, "imported", id+".json")
	sessionPath := filepath.Join(env.dataDir, "sessions", id+".json")

	writeFile(t, importedPath, importedPayload)
	writeFile(t, sessionPath, `{"replayId":"`+id+`","customNames":{}}`)

	if _, err := env.svc.SetReplayTitle(id, "  My   Replay  "); err != nil {
		t.Fatalf("SetReplayTitle failed: %v", err)
	}
	items, err := env.svc.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	if len(items) != 1 || items[0].CustomTitle != "My Replay" {
		t.Fatalf("expected customTitle to be applied in ListReplays, got %+v", items)
	}

	res, err := env.svc.DeleteReplay(id)
	if err != nil {
		t.Fatalf("DeleteReplay failed: %v", err)
	}
	if res.ReplayID != id {
		t.Fatalf("unexpected replayId: %q", res.ReplayID)
	}
	if res.Deleted == nil {
		t.Fatal("deleted must be a non-nil slice")
	}
	for _, want := range []string{"imported/" + id + ".json", "sessions/" + id + ".json", "replay_titles.json"} {
		if !slices.Contains(res.Deleted, want) {
			t.Fatalf("expected deleted list to contain %q, got %v", want, res.Deleted)
		}
	}
	mustNotExist(t, importedPath)
	mustNotExist(t, sessionPath)

	var titles map[string]string
	if raw := env.titlesRaw(); len(raw) > 0 {
		if err := json.Unmarshal(raw, &titles); err != nil {
			t.Fatalf("corrupt replay_titles.json after delete: %v", err)
		}
	}
	if len(titles) != 0 {
		t.Fatalf("expected title override to be removed, got %v", titles)
	}

	// Recreating the replay must not resurrect the old title.
	writeFile(t, importedPath, importedPayload)
	items, err = env.svc.ListReplays()
	if err != nil {
		t.Fatalf("ListReplays failed: %v", err)
	}
	if len(items) != 1 || items[0].CustomTitle != "" {
		t.Fatalf("expected no customTitle after delete, got %+v", items)
	}
}

func TestDeleteVLRRReplayRemovesBundleDir(t *testing.T) {
	env := newDeleteTestEnv(t)
	id := "vrf_match_1"
	bundleDir := filepath.Join(env.vlrrDir, id, "bundle")
	writeFile(t, filepath.Join(bundleDir, "replay.json"), `{"version":1,"mapUrl":"/Game/Maps/Jam/Jam","rounds":[{"index":0}]}`)
	writeFile(t, filepath.Join(bundleDir, "rounds", "r00.bin"), "binary")

	res, err := env.svc.DeleteReplay(id)
	if err != nil {
		t.Fatalf("DeleteReplay failed: %v", err)
	}
	if !slices.Contains(res.Deleted, "vlrr/"+id) {
		t.Fatalf("expected vlrr label in deleted list, got %v", res.Deleted)
	}
	mustNotExist(t, filepath.Join(env.vlrrDir, id))
	if _, err := os.Lstat(env.vlrrDir); err != nil {
		t.Fatalf("vlrr root must survive: %v", err)
	}
}

func TestDeleteV2TReplayRemovesMatchTrioAndSlides(t *testing.T) {
	env := newDeleteTestEnv(t)
	id := "abc123"
	matches := filepath.Join(env.v2tDir, "matches")
	writeFile(t, filepath.Join(matches, id+".json"), importedPayload)
	writeFile(t, filepath.Join(matches, id+"_analytics.json"), `{"schemaVersion":1}`)
	writeFile(t, filepath.Join(matches, id+"_timing.json"), `{"video":"a.mp4"}`)
	writeFile(t, filepath.Join(env.v2tDir, "slides", id, "manifest.json"), `{"slides":[]}`)

	res, err := env.svc.DeleteReplay(id)
	if err != nil {
		t.Fatalf("DeleteReplay failed: %v", err)
	}
	for _, want := range []string{
		"v2t/matches/" + id + ".json",
		"v2t/matches/" + id + "_analytics.json",
		"v2t/matches/" + id + "_timing.json",
		"v2t/slides/" + id,
	} {
		if !slices.Contains(res.Deleted, want) {
			t.Fatalf("expected deleted list to contain %q, got %v", want, res.Deleted)
		}
	}
	for _, gone := range []string{
		filepath.Join(matches, id+".json"),
		filepath.Join(matches, id+"_analytics.json"),
		filepath.Join(matches, id+"_timing.json"),
		filepath.Join(env.v2tDir, "slides", id),
	} {
		mustNotExist(t, gone)
	}
}

func TestDeleteReplayNotFound(t *testing.T) {
	env := newDeleteTestEnv(t)
	if _, err := env.svc.DeleteReplay("does_not_exist"); !errors.Is(err, ErrReplayNotFound) {
		t.Fatalf("expected ErrReplayNotFound, got %v", err)
	}
}

func TestDeleteReplaySessionOnlyIsNotAReplay(t *testing.T) {
	env := newDeleteTestEnv(t)
	id := "session-only"
	sessionPath := filepath.Join(env.dataDir, "sessions", id+".json")
	writeFile(t, sessionPath, `{"replayId":"`+id+`"}`)
	if _, err := env.svc.SetReplayTitle(id, "Orphan Title"); err != nil {
		t.Fatalf("SetReplayTitle failed: %v", err)
	}

	if _, err := env.svc.DeleteReplay(id); !errors.Is(err, ErrReplayNotFound) {
		t.Fatalf("expected ErrReplayNotFound for session-only replay, got %v", err)
	}
	if _, err := os.Lstat(sessionPath); err != nil {
		t.Fatalf("session file must not be deleted when the replay is missing: %v", err)
	}
}

func TestDeleteReplayRejectsUnsafeIDs(t *testing.T) {
	env := newDeleteTestEnv(t)
	outside := filepath.Join(filepath.Dir(env.dataDir), "escape.json")
	writeFile(t, outside, "keep me")

	for _, id := range []string{"..", "../escape", "a/b", "a\\b", "CON.txt", ".hidden", "", "name."} {
		if _, err := env.svc.DeleteReplay(id); err == nil {
			t.Fatalf("expected DeleteReplay(%q) to fail", id)
		}
	}
	if _, err := os.Lstat(outside); err != nil {
		t.Fatalf("traversal target must survive: %v", err)
	}
}

func TestSetReplayTitleValidationAndClear(t *testing.T) {
	env := newDeleteTestEnv(t)
	id := "match.v1-abcdef01"

	res, err := env.svc.SetReplayTitle(id, "  Split   Attack  ")
	if err != nil {
		t.Fatalf("SetReplayTitle failed: %v", err)
	}
	if res.ReplayID != id || res.CustomTitle != "Split Attack" {
		t.Fatalf("unexpected title result: %+v", res)
	}

	res, err = env.svc.SetReplayTitle(id, "   ")
	if err != nil {
		t.Fatalf("clearing title failed: %v", err)
	}
	if res.CustomTitle != "" {
		t.Fatalf("expected empty customTitle after clear, got %q", res.CustomTitle)
	}

	if _, err := env.svc.SetReplayTitle("bad/id", "x"); err == nil {
		t.Fatal("expected invalid replay id to be rejected")
	}
}

func TestSaveVideoExportRequiresDesktopDialog(t *testing.T) {
	env := newDeleteTestEnv(t)
	if _, err := env.svc.SaveVideoExport("0123456789abcdef"); err == nil {
		t.Fatal("expected an error when no native save dialog is wired")
	}
}

func TestReplaySummaryKeepsExistingJSONFields(t *testing.T) {
	raw, err := json.Marshal(library.ReplaySummary{ID: "x", Source: library.SourceV2T, Title: "t", CustomTitle: "custom"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["customTitle"] != "custom" {
		t.Fatalf("expected customTitle in JSON, got %v", decoded)
	}
	if _, ok := decoded["id"]; !ok {
		t.Fatalf("existing fields must be preserved, got %v", decoded)
	}
}
