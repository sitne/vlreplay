package vrf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/replay"
)

const (
	movementStepMs = 40 // 25 Hz
	// MaxVRFBytes caps a local .vrf before parsing. Uploads are already capped
	// at 256 MB; real replays are 50-100 MB, so this only stops accidental
	// multi-hundred-MB inputs from driving a multi-GB parse.
	MaxVRFBytes = 512 << 20
)

// BuildOptions controls how strictly an export is validated.
type BuildOptions struct {
	// StrictTables requires every table a real `vrfkit export --checkpoints`
	// writes. It is on for the .vrf pipeline and off for hand-written fixtures.
	StrictTables bool
}

// coreTables are the tables every vrfkit 0.7.0 export writes and the bundle
// builder reads. A missing one is a truncated/failed export, not an empty
// replay.
var coreTables = []string{
	"fields.parquet",
	"movement.parquet",
	"actors.parquet",
	"events.parquet",
	"net_guids.parquet",
}

// BuildBundleFromExport builds a replay bundle from a vrfkit export directory.
// It tolerates fixture exports that omit optional tables; ParseVRF uses
// BuildBundleFromExportStrict for real exports.
func BuildBundleFromExport(exportDir, bundleDir, replayID string, meta *assets.Metadata, onProgress func(float64, string)) (*replay.Bundle, error) {
	return buildBundleFromExport(exportDir, bundleDir, replayID, meta, onProgress, BuildOptions{})
}

// BuildBundleFromExportStrict is the real-export entry point: every core table
// must exist and match the pinned schema contract.
func BuildBundleFromExportStrict(exportDir, bundleDir, replayID string, meta *assets.Metadata, onProgress func(float64, string)) (*replay.Bundle, error) {
	return buildBundleFromExport(exportDir, bundleDir, replayID, meta, onProgress, BuildOptions{StrictTables: true})
}

// bundleDirLocks serialises builds that target the same cache directory, so two
// parses of the same replay cannot interleave staging/bundle writes.
var bundleDirLocks sync.Map // absolute bundle dir -> *sync.Mutex

func lockBundleDir(dir string) func() {
	key, err := filepath.Abs(dir)
	if err != nil {
		key = dir
	}
	v, _ := bundleDirLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func buildBundleFromExport(
	exportDir, bundleDir, replayID string,
	meta *assets.Metadata,
	onProgress func(float64, string),
	opts BuildOptions,
) (*replay.Bundle, error) {
	unlock := lockBundleDir(bundleDir)
	defer unlock()

	report := func(p float64, msg string) {
		if onProgress != nil {
			onProgress(p, msg)
		}
	}
	report(0.42, "Parquet テーブルを読み込んでいます...")
	manifest, err := readManifest(exportDir)
	if err != nil {
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}
	if opts.StrictTables {
		if err := requireTables(exportDir); err != nil {
			return nil, err
		}
	}

	var (
		actors    []ActorRow
		events    []EventRow
		fields    []FieldRow
		cpFields  []FieldRow
		netGUIDs  []NetGUIDRow
		movements []MovementRow
		readErrs  = make([]error, 6)
		rwg       sync.WaitGroup
	)
	rwg.Add(6)
	go func() {
		defer rwg.Done()
		actors, readErrs[0] = readParquetRows[ActorRow](filepath.Join(exportDir, "actors.parquet"))
	}()
	go func() {
		defer rwg.Done()
		events, readErrs[1] = readParquetRows[EventRow](filepath.Join(exportDir, "events.parquet"))
	}()
	go func() {
		defer rwg.Done()
		fields, readErrs[2] = readFieldsBounded(filepath.Join(exportDir, "fields.parquet"))
	}()
	go func() {
		defer rwg.Done()
		cpFields, readErrs[3] = readCheckpointFieldsBounded(filepath.Join(exportDir, "checkpoint_fields.parquet"))
	}()
	go func() {
		defer rwg.Done()
		netGUIDs, readErrs[4] = readParquetRows[NetGUIDRow](filepath.Join(exportDir, "net_guids.parquet"))
	}()
	go func() {
		defer rwg.Done()
		movements, readErrs[5] = readParquetRows[MovementRow](filepath.Join(exportDir, "movement.parquet"))
	}()
	rwg.Wait()
	for i, e := range readErrs {
		if e == nil {
			continue
		}
		name := []string{"actors.parquet", "events.parquet", "fields.parquet", "checkpoint_fields.parquet", "net_guids.parquet", "movement.parquet"}[i]
		if os.IsNotExist(e) && !opts.StrictTables {
			// Hand-written fixtures may omit tables; real exports go through
			// BuildBundleFromExportStrict, where every core table must exist.
			continue
		}
		return nil, fmt.Errorf("read %s: %w", name, e)
	}

	report(0.58, "プレイヤーとラウンドを構築しています...")
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].TimeMs < fields[j].TimeMs })
	mapURL := manifest.ResolveMapURL()
	durationMs := manifest.ResolveDurationMs()
	rounds, r0AttackerRaw := extractRounds(fields, events, actors, durationMs, meta, mapURL)
	if len(rounds) == 0 {
		return nil, fmt.Errorf("vrfkit export contained no playable rounds")
	}
	if lastEnd := rounds[len(rounds)-1].EndMs; lastEnd > durationMs {
		durationMs = lastEnd
	}
	players, pawnToSlot, psToSlot, inferredTeams := resolvePlayers(manifest, actors, fields, cpFields, netGUIDs, r0AttackerRaw, meta)
	if len(players) == 0 {
		return nil, fmt.Errorf("vrfkit export resolved no players")
	}
	var inferredWarning string
	if inferredTeams > 0 {
		// The roster is still drawn, but the sides came from the manifest order
		// rather than the replay's own team data: say so instead of showing a
		// roster whose colours may all be inverted.
		inferredWarning = fmt.Sprintf("%d 人のチームを特定できず、マニフェスト順から推定しました（陣営・色が実際と異なる可能性があります）", inferredTeams)
	}

	actorClass := make(map[int64]string, len(actors))
	for _, a := range actors {
		if a.ActorNetGUID != 0 && a.ClassPath != "" {
			if _, exists := actorClass[a.ActorNetGUID]; !exists {
				actorClass[a.ActorNetGUID] = a.ClassPath
			}
		}
	}

	// Build the per-round movement binaries and ability tracks first, then
	// release the (large) movement table before the field-derived timelines.
	report(0.64, "移動データ (.bin) を生成しています...")
	roundsDir := filepath.Join(bundleDir, "rounds")
	if err := os.MkdirAll(roundsDir, 0o755); err != nil {
		return nil, err
	}
	crouchBySlot := extractCrouchTimeline(fields, pawnToSlot)
	slotSamples := buildSlotSamples(movements, pawnToSlot, len(players))
	if err := writeMovementBinaries(rounds, slotSamples, crouchBySlot, len(players), bundleDir); err != nil {
		return nil, fmt.Errorf("write movement binaries: %w", err)
	}

	report(0.72, "アビリティを構築しています...")
	abilities := extractAbilities(fields, actors, movements, rounds, meta, players, pawnToSlot, psToSlot)
	movements = nil

	report(0.78, "キル・ダメージ・射撃ログを抽出しています...")
	weaponTimeline := extractWeaponTimeline(fields, pawnToSlot, actorClass, meta)
	ammoTimeline := extractAmmoTimeline(fields, pawnToSlot, psToSlot, netGUIDs)
	economyTimeline := extractEconomyTimeline(fields, psToSlot)
	damages, kills := extractDamagesAndKills(fields, events, rounds, pawnToSlot, psToSlot, actorClass, meta)
	shots := extractShots(fields, manifest, netGUIDs, actorClass, pawnToSlot, psToSlot, rounds, damages)
	hpTimeline := buildHpTimeline(fields, actors, rounds, netGUIDs, pawnToSlot, psToSlot, kills, len(players))

	report(0.86, "スパイクと状態効果を構築しています...")
	carrierTimeline := extractSpikeCarrier(fields, actors, pawnToSlot)
	progressTimeline, defuserByRound := extractSpikeProgress(fields, actors, netGUIDs, rounds, pawnToSlot, carrierTimeline)
	plantedEvents := make([]replay.SpikePlantedEvent, 0, len(rounds))
	for i := range rounds {
		r := &rounds[i]
		if r.PlantMs == nil {
			continue
		}
		planted := replay.SpikePlantedEvent{
			Round:     r.Index,
			T:         *r.PlantMs,
			Site:      r.PlantSite,
			Pos:       r.PlantPos,
			DefuseMs:  r.DefuseMs,
			ExplodeMs: r.ExplodeMs,
		}
		planted.PlanterSlot = carrierSlotAt(carrierTimeline, *r.PlantMs)
		if r.DefuseMs != nil {
			if slot, ok := defuserByRound[r.Index]; ok {
				s := slot
				planted.DefuserSlot = &s
			}
		}
		plantedEvents = append(plantedEvents, planted)
	}
	statusEffects := extractStatusEffects(fields, netGUIDs, pawnToSlot)
	groundVolumes := extractGroundVolumes(fields, actors, netGUIDs, rounds, manifest, exportDir, meta, players, pawnToSlot)
	mapDoors := buildKnownMapDoors(mapURL)
	if dynamicDoors := extractMapDoors(exportDir, mapURL, actors, rounds, netGUIDs, slotSamples, pawnToSlot, psToSlot, players); len(dynamicDoors) > 0 {
		mapDoors = dynamicDoors
	}

	report(0.92, "replay.json を書き出しています...")
	bundle := &replay.Bundle{
		Version:         replay.BundleVersion,
		ReplayID:        replayID,
		MatchID:         manifest.ResolveMatchID(),
		Branch:          manifest.ResolveBranch(),
		MapURL:          mapURL,
		DurationMs:      durationMs,
		TimestampUTC:    "",
		Players:         players,
		Rounds:          rounds,
		Kills:           kills,
		Damages:         damages,
		Shots:           shots,
		HpTimeline:      hpTimeline,
		WeaponTimeline:  weaponTimeline,
		AmmoTimeline:    ammoTimeline,
		EconomyTimeline: economyTimeline,
		Abilities:       abilities,
		GroundVolumes:   groundVolumes,
		StatusEffects:   statusEffects,
		MapDoors:        mapDoors,
		Spike: replay.SpikeTimeline{
			CarrierTimeline:  carrierTimeline,
			ProgressTimeline: progressTimeline,
			PlantedEvents:    plantedEvents,
		},
	}
	if inferredWarning != "" {
		bundle.Warnings = append(bundle.Warnings, inferredWarning)
	}

	raw, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Join(bundleDir, "replay.json"), raw); err != nil {
		return nil, err
	}
	mapName := ""
	if meta != nil {
		if mp, ok := meta.MapsByUrl[mapURL]; ok {
			mapName = mp.DisplayName
		}
	}
	summary := map[string]any{
		"version":    replay.BundleVersion,
		"replayId":   replayID,
		"mapUrl":     mapURL,
		"mapName":    mapName,
		"durationMs": durationMs,
		"roundCount": len(rounds),
	}
	if sRaw, err := json.Marshal(summary); err == nil {
		_ = writeAtomic(filepath.Join(bundleDir, "summary.json"), sRaw)
	}
	return bundle, nil
}

// requireTables refuses a strict export missing any table the bundle builder
// reads.
func requireTables(exportDir string) error {
	var missing []string
	for _, name := range coreTables {
		st, err := os.Stat(filepath.Join(exportDir, name))
		if err != nil || st.IsDir() || st.Size() == 0 {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("vrfkit export is incomplete (missing %v); delete the export and retry", missing)
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vrf-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// replayCacheLock serialises ParseVRF work for one replay ID across goroutines
// in this process (the ingest Manager also bounds cross-replay concurrency).
var replayCacheLock sync.Map // replay id -> *sync.Mutex

func lockReplayID(replayID string) func() {
	v, _ := replayCacheLock.LoadOrStore(replayID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ParseVRF runs the end-to-end Pure Go .vrf -> ReplayBundle pipeline using
// vrfkit.exe and stores the resulting bundle under <DataDir>/replays/<id>/bundle/.
// The export is staged and completed atomically, and a failed build can be
// retried after re-exporting.
func ParseVRF(ctx context.Context, paths config.Paths, vrfPath string, meta *assets.Metadata, onProgress func(float64, string)) (string, error) {
	st, err := os.Stat(vrfPath)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", fmt.Errorf("%s is a directory", vrfPath)
	}
	if st.Size() > MaxVRFBytes {
		return "", fmt.Errorf(".vrf file is %d bytes, larger than the %d byte limit", st.Size(), int64(MaxVRFBytes))
	}
	replayID, err := ComputeReplayID(vrfPath)
	if err != nil {
		return "", fmt.Errorf("compute replay id: %w", err)
	}
	replaysRoot := filepath.Join(paths.DataDir, "replays")
	if paths.DataDir == "" {
		replaysRoot = paths.VLRRReplaysDir
	}
	cacheDir := filepath.Join(replaysRoot, replayID)
	bundleDir := filepath.Join(cacheDir, "bundle")
	exportDir := filepath.Join(cacheDir, "vrfkit_export")

	// Serve a cached bundle before requiring (or downloading) vrfkit at all.
	if BundleUsable(bundleDir) {
		if onProgress != nil {
			onProgress(1.0, "キャッシュ済みのリプレイを使用します")
		}
		return replayID, nil
	}

	vrfkitBin, err := EnsureVRFKit(ctx, paths, onProgress)
	if err != nil {
		return "", err
	}
	if err := CheckVRFKitVersion(ctx, vrfkitBin); err != nil {
		return "", err
	}

	unlock := lockReplayID(replayID)
	defer unlock()
	// Another goroutine may have finished the same replay while we waited.
	if BundleUsable(bundleDir) {
		if onProgress != nil {
			onProgress(1.0, "キャッシュ済みのリプレイを使用します")
		}
		return replayID, nil
	}

	// An export left over from a previous run is reused only when every core
	// table is present; otherwise it is deleted and re-exported.
	if !exportReady(exportDir) {
		if err := os.RemoveAll(exportDir); err != nil {
			return "", err
		}
		if err := RunVRFKitExport(ctx, vrfkitBin, vrfPath, exportDir, onProgress); err != nil {
			return "", err
		}
	}

	if err := buildBundleAtomically(exportDir, bundleDir, replayID, meta, onProgress); err != nil {
		// A stale/corrupt export is the most likely cause: drop it and retry
		// once with a fresh export so a bad cache cannot wedge the replay.
		if err := os.RemoveAll(exportDir); err != nil {
			return "", err
		}
		if err := RunVRFKitExport(ctx, vrfkitBin, vrfPath, exportDir, onProgress); err != nil {
			return "", err
		}
		if err := buildBundleAtomically(exportDir, bundleDir, replayID, meta, onProgress); err != nil {
			return "", err
		}
	}
	if onProgress != nil {
		onProgress(1.0, "解析完了")
	}
	return replayID, nil
}

// buildBundleAtomically builds into a staging directory and swaps it in whole,
// so a failed build never leaves a half-written bundle behind.
func buildBundleAtomically(exportDir, bundleDir, replayID string, meta *assets.Metadata, onProgress func(float64, string)) error {
	stage := bundleDir + ".building"
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if _, err := BuildBundleFromExportStrict(exportDir, stage, replayID, meta, onProgress); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	return replaceDir(stage, bundleDir)
}

// replaceDir replaces dst with src, rolling back to the old dst on failure.
func replaceDir(src, dst string) error {
	old := dst + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Stat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// exportReady reports whether a prior vrfkit export has every core table.
func exportReady(exportDir string) bool {
	if err := requireTables(exportDir); err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(exportDir, "manifest.json"))
	return err == nil && !st.IsDir() && st.Size() > 0
}

// BundleUsable reports whether a cached bundle can be served without reparsing.
func BundleUsable(bundleDir string) bool {
	raw, err := os.ReadFile(filepath.Join(bundleDir, "replay.json"))
	if err != nil || len(raw) == 0 {
		return false
	}
	b, err := replay.LoadVLRR(raw)
	if err != nil {
		return false
	}
	if b.Version != replay.BundleVersion || b.MapURL == "" || len(b.Players) != 10 {
		return false
	}
	if !bundleHasMovementSamples(bundleDir, b) {
		return false
	}
	// summary.json pins the bundle version (matches vlrr's cache check).
	if sumRaw, err := os.ReadFile(filepath.Join(bundleDir, "summary.json")); err == nil {
		var sum struct {
			Version int `json:"version"`
		}
		if json.Unmarshal(sumRaw, &sum) == nil && sum.Version != replay.BundleVersion {
			return false
		}
	}
	return true
}

// bundleHasMovementSamples checks whether the first round's movement binary
// contains at least one valid player pose (flags > 0). Earlier builds wrote
// all-zero binaries due to a movement.parquet column-name mismatch, so this
// automatically invalidates and rebuilds those stale bundles.
func bundleHasMovementSamples(bundleDir string, b *replay.Bundle) bool {
	if b == nil || len(b.Rounds) == 0 {
		return false
	}
	b.SetDir(bundleDir)
	r := b.Rounds[0]
	for _, t := range []int64{r.ResetMs + 1000, r.StartMs + 1000, r.BuyEndMs + 1000, (r.ResetMs + r.EndMs) / 2} {
		fs := b.FrameStateAt(t)
		for _, pl := range fs.Players {
			if pl.Pose.Valid {
				return true
			}
		}
	}
	return false
}
