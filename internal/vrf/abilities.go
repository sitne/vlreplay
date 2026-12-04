package vrf

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

// vrfIgnoreSubstrings mirrors vlrr/ability_catalog.py IGNORE_SUBSTRINGS. The
// embedded replay catalog applies it inside LookupActorAbility, but the generic
// fallback below runs after LookupActorAbility misses, so the same list has to
// be re-applied to keep e.g. ForceModuleProxy or Totem actors out.
var vrfIgnoreSubstrings = []string{
	"_PC_C", "BaseReplayController", "Equippable_", "Gun_", "Mission", "Ceremony",
	"BombGameState", "BombPlayerState", "BaseReplayPlayerState", "BaseTeamState",
	"OwnerExclusivePlayerInfo", "TeamExclusiveTeamInfo", "VOManager", "BombModifierManager",
	"BombDestination", "BombDetonationActor", "TimedBomb", "Bomb_Defuser", "RemakeVote",
	"Rain_Instance", "BlueprintTelemetryActor", "EquippableGroundPickup",
	"EquippablePickupProjectile", "ArmorItem", "ForceModuleProxy", "ForceProxyManager",
	"ArenaCover", "LineCapture", "_CAT", "TheaterLights", "Breakable_Simple",
	"FXC_Finisher_Destructible", "TrajectoryWarning", "Projectile_Neon_C_Tunnel_Cosmetic",
	"GameObject_Mage_X_TidalWave_Chunk", "GameObject_Thorne_E_Wall_Fortifying.",
	"GameObject_Cashew_X_SegmentManager", "Penalty_Totem", "Totem", "Drawbridge_MinimapObject",
}

// abilityCategories mirrors the generic fallback in ability_catalog.py.
type genericAbility struct {
	name     string
	category string
	shape    string
	color    string
	radiusCm float64
}

// classifyAbilityActor ports ability_catalog.classify_ability_actor. The exact
// catalog lives in internal/replay (shared with the UI) and is used first; the
// generic family fallback is implemented here because it is only needed to
// build bundle ability instances.
func classifyAbilityActor(cp string, meta *assets.Metadata) (*replay.ActorAbilityRule, bool) {
	if cp == "" {
		return nil, false
	}
	leaf := leafOf(cp)
	if strings.HasPrefix(leaf, "Ability_") || strings.HasPrefix(leaf, "Gun_") {
		return nil, false
	}
	if rule, ok := replay.LookupActorAbility(cp); ok {
		return rule, true
	}
	for _, ign := range vrfIgnoreSubstrings {
		if strings.Contains(cp, ign) {
			return nil, false
		}
	}
	if !strings.Contains(cp, "/Characters/") {
		return nil, false
	}
	low := strings.ToLower(leaf)
	if !strings.HasPrefix(low, "gameobject_") && !strings.HasPrefix(low, "projectile_") &&
		!strings.HasPrefix(low, "pawn_") && !strings.HasPrefix(low, "aipawn_") &&
		!strings.HasPrefix(low, "zone_") && !strings.HasPrefix(low, "patch_") &&
		!strings.HasPrefix(low, "actor_") {
		return nil, false
	}
	// Astra's placed Stars live under /Characters/Rift/.../Ability_X/... in UE
	// because Astral Form is entered with the X key. CosmicDivide is already
	// matched by actor_catalog.json above; any remaining Rift _X_ / Ability_X
	// point/target actor is a placed Star and must use the Passive (Astral Form)
	// slot icon rather than Ultimate (Cosmic Divide).
	if strings.Contains(cp, "/Characters/Rift/") &&
		!strings.Contains(low, "cosmicdivide") &&
		!strings.Contains(low, "wall") &&
		(strings.Contains(low, "star") || strings.Contains(low, "target") || strings.Contains(low, "astral") ||
			strings.Contains(cp, "/Ability_X/") || strings.Contains(cp, "_X_")) {
		passiveSlot := "Passive"
		return &replay.ActorAbilityRule{
			Match:        leaf,
			Name:         "Astra Star",
			Category:     "star",
			Shape:        "point",
			Color:        "#a855f7",
			RadiusCm:     140,
			AbilitySlot:  &passiveSlot,
			IsPersistent: true,
		}, true
	}
	name := humanizeAbilityLeaf(leaf)
	slotHint := inferAbilitySlotCode(cp)
	g := genericAbility{name: name, category: "other", shape: "point", color: "#94a3b8", radiusCm: 150}
	switch {
	case strings.Contains(low, "smoke") || strings.Contains(low, "cage"):
		g.category, g.shape, g.color, g.radiusCm = "smoke", "circle", "#94a3b8", 400
	case strings.Contains(low, "wall") || strings.Contains(low, "barrier") ||
		strings.Contains(low, "tunnel") || strings.Contains(low, "screen"):
		g.category, g.shape, g.color, g.radiusCm = "wall", "wall", "#38bdf8", 130
	case strings.Contains(low, "molotov") || strings.Contains(low, "fire") ||
		strings.Contains(low, "decay") || strings.Contains(low, "explosion") ||
		strings.Contains(low, "mortar") || strings.Contains(low, "patch"):
		g.category, g.shape, g.color, g.radiusCm = "molly", "circle", "#f97316", 425
	case strings.Contains(low, "slow") || strings.Contains(low, "pull") || strings.Contains(low, "grav"):
		g.category, g.shape, g.color, g.radiusCm = "slow", "circle", "#38bdf8", 450
	case strings.Contains(low, "flash") || strings.Contains(low, "blind") ||
		strings.Contains(low, "concuss") || strings.Contains(low, "shock"):
		g.category, g.shape, g.color, g.radiusCm = "flash", "point", "#facc15", 120
	case strings.Contains(low, "sonar") || strings.Contains(low, "recon") ||
		strings.Contains(low, "reveal") || strings.Contains(low, "dart") || strings.Contains(low, "camera"):
		g.category, g.shape, g.color, g.radiusCm = "recon", "circle", "#38bdf8", 350
	case strings.Contains(low, "turret"):
		g.category, g.shape, g.color, g.radiusCm = "turret", "point", "#facc15", 140
	case strings.Contains(low, "trap") || strings.Contains(low, "wire") ||
		strings.Contains(low, "sensor") || strings.Contains(low, "tether"):
		g.category, g.shape, g.color, g.radiusCm = "trap", "point", "#eab308", 130
	case strings.Contains(low, "drone") || strings.HasPrefix(low, "pawn_") || strings.HasPrefix(low, "aipawn_"):
		g.category, g.shape, g.color, g.radiusCm = "drone", "point", "#a3e635", 130
	case strings.HasPrefix(low, "projectile_"):
		g.category, g.shape, g.color, g.radiusCm = "projectile", "point", "#cbd5e1", 85
	}
	var slotPtr *string
	if slotHint != "" {
		slot := slotHint
		slotPtr = &slot
	}
	return &replay.ActorAbilityRule{
		Match:        leaf,
		Name:         g.name,
		Category:     g.category,
		Shape:        g.shape,
		Color:        g.color,
		RadiusCm:     g.radiusCm,
		AbilitySlot:  slotPtr,
		IsPersistent: true,
	}, true
}

// humanizeAbilityLeaf ports ability_catalog._humanize_leaf.
func humanizeAbilityLeaf(leaf string) string {
	clean := strings.TrimSuffix(leaf, "_C")
	rawParts := strings.Split(clean, "_")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		switch p {
		case "GameObject", "Gameobject", "Projectile", "Zone", "Patch", "Pawn", "AIPawn", "Actor", "":
			continue
		}
		parts = append(parts, p)
	}
	if len(parts) >= 3 && (parts[1] == "4" || parts[1] == "E" || parts[1] == "Q" || parts[1] == "X" || parts[1] == "C") {
		parts = parts[2:]
	}
	if len(parts) == 0 {
		return clean
	}
	return strings.Join(parts, " ")
}

// inferAbilitySlotCode maps a class path's ability slot code to the assets
// ability slot key (vlrr's _infer_ability_slot).
func inferAbilitySlotCode(cp string) string {
	m := abilitySlotCodeRe.FindStringSubmatch(cp)
	if len(m) < 2 {
		return ""
	}
	switch m[1] {
	case "4", "C":
		return "Grenade"
	case "Q":
		return "Ability1"
	case "E":
		return "Ability2"
	case "X":
		return "Ultimate"
	}
	return ""
}

// abilityTrackPoint is a reusable track point during extraction.
type abilityTrackPoint struct {
	t   int64
	x   float64
	y   float64
	z   float64
	yaw *float64
}

func (p abilityTrackPoint) toBundle() replay.AbilityTrackPoint {
	return replay.AbilityTrackPoint{T: p.t, X: p.x, Y: p.y, Z: p.z, Yaw: p.yaw}
}

// actorLife is one open/close pair of an ability actor.
type actorLife struct {
	guid      int64
	classPath string
	openMs    int64
	closeMs   *int64
	openPos   []float64
	openYaw   *float64
}

// abilityLifetimes pairs every actor open with the close after it, keeping
// reopened actors as separate instances (vlrr's ability pairing, not
// first-open/last-close).
func abilityLifetimes(actors []ActorRow) []actorLife {
	type pendingOpen struct {
		t   int64
		pos []float64
		yaw *float64
		cp  string
	}
	events := make(map[int64][]ActorRow, 256)
	var order []int64
	for _, a := range actors {
		if a.ActorNetGUID == 0 {
			continue
		}
		if a.Event != "open" && a.Event != "close" && a.Event != "dormant" {
			continue
		}
		if a.Event == "open" && a.ClassPath == "" {
			continue
		}
		if _, ok := events[a.ActorNetGUID]; !ok {
			order = append(order, a.ActorNetGUID)
		}
		events[a.ActorNetGUID] = append(events[a.ActorNetGUID], a)
	}
	var out []actorLife
	for _, guid := range order {
		evs := events[guid]
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].TimeMs < evs[j].TimeMs })
		var pending *pendingOpen
		flush := func(closeMs *int64) {
			if pending == nil {
				return
			}
			out = append(out, actorLife{
				guid: guid, classPath: pending.cp, openMs: pending.t,
				closeMs: closeMs, openPos: pending.pos, openYaw: pending.yaw,
			})
			pending = nil
		}
		for _, e := range evs {
			switch e.Event {
			case "open":
				flush(nil)
				p := openPosOf(e)
				var yaw *float64
				if e.SpawnYaw != nil {
					v := math.Round(float64(*e.SpawnYaw)*10) / 10
					yaw = &v
				}
				pending = &pendingOpen{t: e.TimeMs, pos: p, yaw: yaw, cp: e.ClassPath}
			case "close":
				if pending != nil {
					t := e.TimeMs
					flush(&t)
				}
			}
		}
		flush(nil)
	}
	return out
}

func openPosOf(a ActorRow) []float64 {
	if a.SpawnX == nil || a.SpawnY == nil {
		return nil
	}
	z := 0.0
	if a.SpawnZ != nil {
		z = float64(*a.SpawnZ)
	}
	return []float64{math.Round(float64(*a.SpawnX)*10) / 10, math.Round(float64(*a.SpawnY)*10) / 10, math.Round(z*10) / 10}
}

// extractAbilityTracks builds per-actor tracks:
//   - ReplicatedMovement JSON rows (untyped movers),
//   - MulticastAddSmokeScreenPoint.Translation wall points,
//   - then, when movement.parquet carries the actor, vlrr's adaptive
//     downsampling of the 25 Hz movement stream.
func extractAbilityTracks(fields []FieldRow, movements []MovementRow, abilityGUIDs map[int64]bool, classByGUID map[int64]string) (map[int64][]abilityTrackPoint, map[int64][]abilityTrackPoint) {
	tracks := make(map[int64][]abilityTrackPoint, 128)
	wallPoints := make(map[int64][]abilityTrackPoint, 128)

	for i := range fields {
		f := &fields[i]
		switch f.FieldName {
		case "ReplicatedMovement":
			if f.ValueStr == nil || *f.ValueStr == "" {
				continue
			}
			var mv struct {
				Location struct {
					X *float64 `json:"x"`
					Y *float64 `json:"y"`
					Z *float64 `json:"z"`
				} `json:"location"`
				Rotation struct {
					Yaw *float64 `json:"yaw"`
				} `json:"rotation"`
			}
			if err := json.Unmarshal([]byte(*f.ValueStr), &mv); err != nil {
				continue
			}
			if mv.Location.X == nil || mv.Location.Y == nil || !abilityGUIDs[f.ActorNetGUID] {
				continue
			}
			z := 0.0
			if mv.Location.Z != nil {
				z = *mv.Location.Z
			}
			pt := abilityTrackPoint{t: f.TimeMs, x: round1(*mv.Location.X), y: round1(*mv.Location.Y), z: round1(z)}
			if mv.Rotation.Yaw != nil {
				y := round1(*mv.Rotation.Yaw)
				pt.yaw = &y
			}
			tracks[f.ActorNetGUID] = append(tracks[f.ActorNetGUID], pt)
		}
	}
	// Actors whose ReplicatedMovement vrfkit could not type: decode the raw
	// payload ourselves (vlrr's fallback), then merge with the JSON track.
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "ReplicatedMovement" || f.ValueStr != nil || f.RawBits == nil ||
			f.BitCount == nil || *f.BitCount <= 0 || !abilityGUIDs[f.ActorNetGUID] {
			continue
		}
		leaf := leafOf(classByGUID[f.ActorNetGUID])
		isPawn := strings.HasPrefix(leaf, "Pawn_") || strings.HasPrefix(leaf, "AIPawn_")
		x, y, z, yaw, ok := decodeRepMovementBits(f.RawBits, int(*f.BitCount), isPawn)
		if !ok {
			continue
		}
		yR := round1(y)
		yawR := round1(yaw)
		tracks[f.ActorNetGUID] = append(tracks[f.ActorNetGUID], abilityTrackPoint{
			t: f.TimeMs, x: round1(x), y: yR, z: round1(z), yaw: &yawR,
		})
	}

	// Downsample the ReplicatedMovement stream to >=35 ms steps (vlrr keeps the
	// first point and then one per 35 ms window).
	for guid, pts := range tracks {
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
		kept := make([]abilityTrackPoint, 0, len(pts))
		for _, p := range pts {
			if len(kept) == 0 || p.t-kept[len(kept)-1].t >= 35 {
				kept = append(kept, p)
			}
		}
		tracks[guid] = kept
	}

	// Wall point RPCs: Translation fields carry '(x,y,z)' in value_str, the
	// Vyse/Neon wall-segment RPCs carry three little-endian doubles in raw_bits.
	wallStart := make(map[int64][]abilityTrackPoint, 32)
	wallEnd := make(map[int64][]abilityTrackPoint, 32)
	addWallPoint := func(guid int64, t int64, x, y, z float64, yaw *float64) {
		if _, ok := abilityGUIDs[guid]; !ok {
			return
		}
		wallPoints[guid] = append(wallPoints[guid], abilityTrackPoint{t: t, x: round1(x), y: round1(y), z: round1(z), yaw: yaw})
	}
	for i := range fields {
		f := &fields[i]
		switch f.FieldName {
		case "MulticastAddSmokeScreenPoint.Translation":
			if v, ok := parseVec3(f.ValueStr); ok {
				addWallPoint(f.ActorNetGUID, f.TimeMs, v[0], v[1], v[2], nil)
			}
		case "MulticastAddAnchor.Translation", "MulticastAddTunnelPoint.Translation",
			"MulticastInitializeTrapAnchors.WallStartPoint", "MulticastInitializeWall.WallStartLocation",
			"MulticastInitializeTrapAnchors.WallEndPoint", "MulticastInitializeWall.WallEndLocation":
			v, ok := rawVec3(f.RawBits)
			if !ok {
				v, ok = parseVec3(f.ValueStr)
			}
			if !ok {
				continue
			}
			switch f.FieldName {
			case "MulticastAddAnchor.Translation", "MulticastAddTunnelPoint.Translation":
				addWallPoint(f.ActorNetGUID, f.TimeMs, v[0], v[1], v[2], nil)
			case "MulticastInitializeTrapAnchors.WallStartPoint", "MulticastInitializeWall.WallStartLocation":
				wallStart[f.ActorNetGUID] = append(wallStart[f.ActorNetGUID], abilityTrackPoint{t: f.TimeMs, x: round1(v[0]), y: round1(v[1]), z: round1(v[2])})
			default:
				wallEnd[f.ActorNetGUID] = append(wallEnd[f.ActorNetGUID], abilityTrackPoint{t: f.TimeMs, x: round1(v[0]), y: round1(v[1]), z: round1(v[2])})
			}
		}
	}
	// Pair each wall start with the closest wall end within 300 ms.
	for guid, starts := range wallStart {
		ends := wallEnd[guid]
		used := make(map[int]bool, len(ends))
		sort.SliceStable(starts, func(i, j int) bool { return starts[i].t < starts[j].t })
		sort.SliceStable(ends, func(i, j int) bool { return ends[i].t < ends[j].t })
		for _, sp := range starts {
			best := -1
			bestDelta := int64(301)
			for ei := range ends {
				if used[ei] {
					continue
				}
				d := ends[ei].t - sp.t
				if d < 0 {
					d = -d
				}
				if d < bestDelta {
					bestDelta = d
					best = ei
				}
			}
			if best >= 0 {
				used[best] = true
				wallPoints[guid] = append(wallPoints[guid], sp, ends[best])
			}
		}
	}
	for guid, pts := range wallPoints {
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
		wallPoints[guid] = pts
	}

	// Adaptive movement.parquet tracks replace the JSON stream where present.
	if len(abilityGUIDs) > 0 {
		byGUID := make(map[int64][]abilityTrackPoint, len(abilityGUIDs))
		for _, mv := range movements {
			if !abilityGUIDs[mv.CharacterNetGUID] {
				continue
			}
			x, y, z := float64(mv.PosX), float64(mv.PosY), float64(mv.PosZ)
			if !isFinite(x) || !isFinite(y) || !isFinite(z) {
				continue
			}
			if math.Abs(x-parkX) < parkRadius && math.Abs(z-parkZ) < parkRadius {
				continue
			}
			yaw := round1(float64(mv.Yaw))
			byGUID[mv.CharacterNetGUID] = append(byGUID[mv.CharacterNetGUID], abilityTrackPoint{
				t: mv.TimeMs, x: round1(x), y: round1(y), z: round1(z), yaw: &yaw,
			})
		}
		for guid, pts := range byGUID {
			sort.SliceStable(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
			if kept := downsampleAbilityTrack(pts); len(kept) >= 2 {
				tracks[guid] = kept
			}
		}
	}
	return tracks, wallPoints
}

// downsampleAbilityTrack ports vlrr's adaptive downsampling: keep a point when
// the actor moved >=18 cm in XY, >=25 cm in Z or turned >=2.5 degrees, at most
// one point per 35 ms, and keep an interior point when a long gap follows.
func downsampleAbilityTrack(pts []abilityTrackPoint) []abilityTrackPoint {
	if len(pts) == 0 {
		return nil
	}
	kept := make([]abilityTrackPoint, 0, len(pts)/4+2)
	var lastSeen *abilityTrackPoint
	kept = append(kept, pts[0])
	lastSeen = &pts[0]
	for i := 1; i < len(pts); i++ {
		p := &pts[i]
		prev := &kept[len(kept)-1]
		moved := math.Hypot(p.x-prev.x, p.y-prev.y) >= 18 ||
			math.Abs(p.z-prev.z) >= 25 ||
			angleDiff(p.yaw, prev.yaw) >= 2.5
		if moved && p.t-prev.t >= 35 {
			if lastSeen != nil && lastSeen.t > prev.t && p.t-prev.t >= 120 && lastSeen.t < p.t {
				kept = append(kept, *lastSeen)
			}
			kept = append(kept, *p)
		}
		lastSeen = p
	}
	if lastSeen != nil && len(kept) > 0 && kept[len(kept)-1].t != lastSeen.t {
		kept = append(kept, *lastSeen)
	}
	return kept
}

func angleDiff(a, b *float64) float64 {
	if a == nil || b == nil {
		return 0
	}
	d := math.Mod(*a-*b+540, 360) - 180
	if d < 0 {
		d = -d
	}
	return d
}

func isFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// rawVec3 decodes three little-endian float64s.
func rawVec3(raw []byte) ([]float64, bool) {
	if len(raw) < 24 {
		return nil, false
	}
	out := make([]float64, 3)
	for i := 0; i < 3; i++ {
		bits := uint64(raw[i*8]) | uint64(raw[i*8+1])<<8 | uint64(raw[i*8+2])<<16 | uint64(raw[i*8+3])<<24 |
			uint64(raw[i*8+4])<<32 | uint64(raw[i*8+5])<<40 | uint64(raw[i*8+6])<<48 | uint64(raw[i*8+7])<<56
		out[i] = math.Float64frombits(bits)
		if !isFinite(out[i]) || math.Abs(out[i]) > 1e6 {
			return nil, false
		}
	}
	return out, true
}

// extractAbilities ports vlrr's ability instance builder: classify every
// spawned effect actor (with the Ability_/Gun_ leaf guard), pair open/close
// lifetimes, resolve owner slot/team/icon and attach movement tracks, wall
// points and flight paths.
func extractAbilities(
	fields []FieldRow,
	actors []ActorRow,
	movements []MovementRow,
	rounds []replay.Round,
	meta *assets.Metadata,
	players []replay.Player,
	pawnToSlot, psToSlot map[int64]int,
) []replay.AbilityInstance {
	// Owner resolution: CreatedByCharacter / Instigator / Owner writes.
	ownerSlot := make(map[int64]int, 512)
	ownerFirst := make(map[int64]bool, 512)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "CreatedByCharacter" && f.FieldName != "Instigator" && f.FieldName != "Owner" {
			continue
		}
		v, ok := fieldInt(f)
		if !ok || v == 0 {
			continue
		}
		if s, ok := pawnToSlot[v]; ok {
			ownerSlot[f.ActorNetGUID] = s
			ownerFirst[f.ActorNetGUID] = true
		} else if s, ok := psToSlot[v]; ok && !ownerFirst[f.ActorNetGUID] {
			ownerSlot[f.ActorNetGUID] = s
		}
	}

	lives := abilityLifetimes(actors)
	var abilityLifes []actorLife
	abilityGUIDs := make(map[int64]bool, len(lives))
	rules := make(map[int64]*replay.ActorAbilityRule, len(lives))
	classByGUID := make(map[int64]string, len(lives))
	for _, life := range lives {
		rule, ok := classifyAbilityActor(life.classPath, meta)
		if !ok {
			continue
		}
		abilityLifes = append(abilityLifes, life)
		abilityGUIDs[life.guid] = true
		if _, exists := rules[life.guid]; !exists {
			rules[life.guid] = rule
			classByGUID[life.guid] = life.classPath
		}
	}
	tracks, wallPointsByActor := extractAbilityTracks(fields, movements, abilityGUIDs, classByGUID)

	slotAgent := make(map[int]string, len(players))
	slotStart := make(map[int]string, len(players))
	for _, p := range players {
		slotAgent[p.Slot] = strings.ToLower(p.DeveloperName)
		slotStart[p.Slot] = p.StartTeam
	}
	teamAt := func(slot int, rIdx int) *string {
		start, ok := slotStart[slot]
		if !ok || rIdx < 0 || rIdx >= len(rounds) {
			return nil
		}
		team := "defender"
		if start == rounds[rIdx].AttackerStartTeam {
			team = "attacker"
		}
		return &team
	}
	resolveIcon := func(rule *replay.ActorAbilityRule, classPath string, slot int) *string {
		if meta == nil {
			return nil
		}
		dev := agentDevFromClass(classPath)
		if dev == "" {
			dev = slotAgent[slot]
		}
		ag, ok := meta.AgentsByDev[dev]
		if !ok {
			return nil
		}
		if rule.AbilitySlot != nil {
			if entry, ok := ag.Abilities[*rule.AbilitySlot]; ok && entry.IconPath != nil {
				return entry.IconPath
			}
		}
		lowName := strings.ToLower(rule.Name)
		for _, entry := range ag.Abilities {
			dn := strings.ToLower(entry.DisplayName)
			if dn == "" || entry.IconPath == nil {
				continue
			}
			if dn == lowName || strings.Contains(lowName, dn) || strings.Contains(dn, lowName) {
				return entry.IconPath
			}
		}
		return nil
	}

	// Spline-driven wave / moving-cover fields (Trajectory + ServerPosition +
	// LingerWallStopPosition) and TidalWave chunk parenting.
	splineByActor := make(map[int64][]*FieldRow, 32)
	for i := range fields {
		f := &fields[i]
		switch f.FieldName {
		case "ServerPosition", "SpeedAlongSpline", "MulticastWallStartLinger.LingerWallStopPosition",
			"MulticastStopWave", "Trajectory":
			splineByActor[f.ActorNetGUID] = append(splineByActor[f.ActorNetGUID], f)
		}
	}
	rawOwnerGuid := make(map[int64]int64, 256)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "Owner" {
			continue
		}
		if v, ok := fieldInt(f); ok && v != 0 {
			rawOwnerGuid[f.ActorNetGUID] = v
		}
	}
	chunkOpenMs := make(map[int64]int64, 16)
	chunksByParent := make(map[int64][]int64, 8)
	for _, a := range actors {
		if a.Event != "open" || !strings.Contains(a.ClassPath, "TidalWave_Chunk") {
			continue
		}
		if _, exists := chunkOpenMs[a.ActorNetGUID]; exists {
			continue
		}
		chunkOpenMs[a.ActorNetGUID] = a.TimeMs
		if parent, ok := rawOwnerGuid[a.ActorNetGUID]; ok {
			chunksByParent[parent] = append(chunksByParent[parent], a.ActorNetGUID)
		}
	}
	buildSplineTracks := func(ag int64, openMs int64, closeMs *int64, openPos []float64, openYaw float64, openCP string) ([]replay.AbilityTrackPoint, *int64) {
		if len(openPos) < 2 {
			return nil, nil
		}
		srcAG := ag
		if chunks := chunksByParent[ag]; len(chunks) > 0 {
			bestScore := [4]float64{math.Inf(-1), 0, 0, 0}
			for _, cg := range chunks {
				crows := splineByActor[cg]
				hasLinger := 0.0
				posVals := make([]float64, 0, len(crows))
				for _, r := range crows {
					switch r.FieldName {
					case "MulticastWallStartLinger.LingerWallStopPosition":
						hasLinger = 1
					case "ServerPosition":
						if len(r.RawBits) == 4 {
							v := math.Float32frombits(uint32(r.RawBits[0]) | uint32(r.RawBits[1])<<8 |
								uint32(r.RawBits[2])<<16 | uint32(r.RawBits[3])<<24)
							if isFinite(float64(v)) {
								posVals = append(posVals, float64(v))
							}
						}
					}
				}
				maxPos := 0.0
				for _, v := range posVals {
					if v > maxPos {
						maxPos = v
					}
				}
				delta := float64(absI64(chunkOpenMs[cg] - openMs))
				score := [4]float64{hasLinger, float64(len(posVals)), maxPos, -delta}
				if score[0] > bestScore[0] ||
					(score[0] == bestScore[0] && score[1] > bestScore[1]) ||
					(score[0] == bestScore[0] && score[1] == bestScore[1] && score[2] > bestScore[2]) ||
					(score[0] == bestScore[0] && score[1] == bestScore[1] && score[2] == bestScore[2] && score[3] > bestScore[3]) {
					bestScore = score
					srcAG = cg
				}
			}
		}
		srcRows := splineByActor[srcAG]
		parentRows := splineByActor[ag]
		if srcAG == ag {
			parentRows = nil
		}
		if len(srcRows) == 0 && len(parentRows) == 0 {
			return nil, nil
		}
		stepCm := 137.5
		if strings.Contains(openCP, "TidalWave") {
			stepCm = 200
		}
		for _, r := range srcRows {
			if r.FieldName != "Trajectory" || len(r.RawBits) < 58 {
				continue
			}
			readF64 := func(off int) float64 {
				var buf [8]byte
				copy(buf[:], r.RawBits[off:off+8])
				return math.Float64frombits(binary.LittleEndian.Uint64(buf[:]))
			}
			x0, y0 := readF64(5), readF64(13)
			x1, y1 := readF64(34), readF64(42)
			if isFinite(x0) && isFinite(y0) && isFinite(x1) && isFinite(y1) {
				d := math.Hypot(x1-x0, y1-y0)
				if d >= 20 && d <= 1000 {
					stepCm = d
					break
				}
			}
		}
		posMap := make(map[int64]float64, 256)
		var stopTLinger, stopTWave *int64
		var stopU *float64
		for _, r := range append(append([]*FieldRow{}, srcRows...), parentRows...) {
			switch r.FieldName {
			case "ServerPosition":
				if len(r.RawBits) == 4 {
					u := math.Float32frombits(uint32(r.RawBits[0]) | uint32(r.RawBits[1])<<8 |
						uint32(r.RawBits[2])<<16 | uint32(r.RawBits[3])<<24)
					if isFinite(float64(u)) && u >= 0 && u <= 100 {
						posMap[r.TimeMs] = float64(u)
					}
				}
			case "MulticastWallStartLinger.LingerWallStopPosition":
				if r.ValueF64 != nil && isFinite(*r.ValueF64) && *r.ValueF64 >= 0 && *r.ValueF64 <= 100 {
					if stopTLinger == nil || r.TimeMs < *stopTLinger {
						t := r.TimeMs
						stopTLinger = &t
						v := *r.ValueF64
						stopU = &v
					}
				}
			case "MulticastStopWave":
				if stopTWave == nil || r.TimeMs < *stopTWave {
					t := r.TimeMs
					stopTWave = &t
				}
			}
		}
		var stopMs *int64
		if stopTLinger != nil {
			stopMs = stopTLinger
		} else {
			stopMs = stopTWave
		}
		if stopTLinger != nil && stopU != nil {
			posMap[*stopTLinger] = *stopU
		}
		if len(posMap) == 0 {
			return nil, stopMs
		}
		samples := make([][2]int64, 0, len(posMap)) // t, u bits
		uByT := make(map[int64]float64, len(posMap))
		for t, u := range posMap {
			samples = append(samples, [2]int64{t, int64(math.Float64bits(u))})
			uByT[t] = u
		}
		sort.Slice(samples, func(i, j int) bool { return samples[i][0] < samples[j][0] })
		endMs := samples[len(samples)-1][0]
		if closeMs != nil {
			endMs = *closeMs
		}
		if endMs < openMs {
			endMs = openMs
		}
		tsSet := make(map[int64]bool, 128)
		for t := openMs; t <= endMs; t += 50 {
			tsSet[t] = true
		}
		tsSet[openMs] = true
		tsSet[endMs] = true
		if stopMs != nil && *stopMs >= openMs && *stopMs <= endMs {
			tsSet[*stopMs] = true
		}
		tsGrid := make([]int64, 0, len(tsSet))
		for t := range tsSet {
			tsGrid = append(tsGrid, t)
		}
		sort.Slice(tsGrid, func(i, j int) bool { return tsGrid[i] < tsGrid[j] })
		rad := openYaw * math.Pi / 180
		cosY, sinY := math.Cos(rad), math.Sin(rad)
		out := make([]replay.AbilityTrackPoint, 0, len(tsGrid))
		sIdx := 0
		nS := len(samples)
		for _, tCur := range tsGrid {
			for sIdx+1 < nS && samples[sIdx+1][0] <= tCur {
				sIdx++
			}
			var uVal float64
			switch {
			case tCur <= samples[0][0]:
				uVal = uByT[samples[0][0]]
			case sIdx+1 < nS:
				t0, t1 := samples[sIdx][0], samples[sIdx+1][0]
				u0, u1 := uByT[t0], uByT[t1]
				frac := 0.0
				if t1 > t0 {
					frac = float64(tCur-t0) / float64(t1-t0)
				}
				if frac < 0 {
					frac = 0
				} else if frac > 1 {
					frac = 1
				}
				uVal = u0 + (u1-u0)*frac
			case stopU != nil:
				uVal = *stopU
			default:
				uVal = uByT[samples[nS-1][0]]
			}
			dist := uVal * stepCm
			yaw := openYaw
			out = append(out, replay.AbilityTrackPoint{
				T: tCur, X: round1(openPos[0] + cosY*dist), Y: round1(openPos[1] + sinY*dist),
				Z: round1(openPos[2]), Yaw: &yaw,
			})
		}
		return out, stopMs
	}

	// Group lifetimes per actor so sequence numbers follow per-actor order.
	sort.SliceStable(abilityLifes, func(i, j int) bool {
		if abilityLifes[i].openMs != abilityLifes[j].openMs {
			return abilityLifes[i].openMs < abilityLifes[j].openMs
		}
		return abilityLifes[i].guid < abilityLifes[j].guid
	})
	seq := make(map[int64]int, len(lives))
	out := make([]replay.AbilityInstance, 0, len(abilityLifes))
	for _, life := range abilityLifes {
		rule := rules[life.guid]
		rIdx := roundIndexForTime(rounds, life.openMs)
		var slotPtr *int
		if s, ok := ownerSlot[life.guid]; ok {
			s := s
			slotPtr = &s
		}
		closeMs := life.closeMs
		effClose := closeMs
		if effClose == nil && rIdx >= 0 && rIdx < len(rounds) {
			end := rounds[rIdx].EndMs
			effClose = &end
		}
		trackPts := make([]replay.AbilityTrackPoint, 0, 16)
		for _, p := range tracks[life.guid] {
			if p.t < life.openMs {
				continue
			}
			if closeMs != nil && p.t > *closeMs {
				continue
			}
			trackPts = append(trackPts, p.toBundle())
		}
		if life.openPos == nil && len(trackPts) > 0 {
			life.openPos = []float64{trackPts[0].X, trackPts[0].Y, trackPts[0].Z}
		}
		// vlrr synthesises the Nightfall wave path when the wave actor carries
		// no replicated movement: 38 m over 2.7 s along the spawn yaw.
		waveStopMs := int64(0)
		if len(trackPts) == 0 && strings.Contains(life.classPath, "BountyHunter_X_WaveForm") &&
			len(life.openPos) >= 2 && life.openYaw != nil {
			const travelMs = 2700
			const maxDistCm = 3800.0
			const totalMs = 3300
			if effClose == nil || *effClose > life.openMs+totalMs {
				end := life.openMs + totalMs
				effClose = &end
			}
			rad := *life.openYaw * math.Pi / 180
			cosY, sinY := math.Cos(rad), math.Sin(rad)
			for t := life.openMs; t <= *effClose; t += 50 {
				frac := float64(t-life.openMs) / travelMs
				if frac > 1 {
					frac = 1
				}
				trackPts = append(trackPts, replay.AbilityTrackPoint{
					T:   t,
					X:   round1(life.openPos[0] + cosY*(frac*maxDistCm)),
					Y:   round1(life.openPos[1] + sinY*(frac*maxDistCm)),
					Z:   round1(life.openPos[2]),
					Yaw: life.openYaw,
				})
			}
			waveStopMs = life.openMs + travelMs
		}
		// Spline-driven waves (Reckoning) and moving cover (Contingency) follow
		// a leading-chunk ServerPosition spline rather than replicated movement.
		splineStopMs := int64(-1)
		if strings.Contains(life.classPath, "MovingCover") || strings.Contains(life.classPath, "TidalWave") ||
			len(splineByActor[life.guid]) > 0 {
			if life.openYaw != nil {
				if sp, stop := buildSplineTracks(life.guid, life.openMs, effClose, life.openPos, *life.openYaw, life.classPath); len(sp) > 0 {
					trackPts = sp
					if stop != nil {
						splineStopMs = *stop
					}
				} else if stop != nil {
					splineStopMs = *stop
				}
			}
		}
		wallPts := make([]replay.AbilityTrackPoint, 0, 8)
		for _, p := range wallPointsByActor[life.guid] {
			if p.t < life.openMs {
				continue
			}
			if closeMs != nil && p.t > *closeMs {
				continue
			}
			wallPts = append(wallPts, p.toBundle())
		}
		mergedMeta := map[string]any{}
		for k, v := range rule.Meta {
			mergedMeta[k] = v
		}
		if strings.Contains(life.classPath, "Sprinter_4_Tunnel") {
			mergedMeta["corridorWidthCm"] = 400
		}
		if waveStopMs > 0 {
			mergedMeta["stopMs"] = waveStopMs
		}
		if splineStopMs >= 0 {
			mergedMeta["stopMs"] = splineStopMs
		}
		if len(mergedMeta) == 0 {
			mergedMeta = nil
		}
		icon := resolveIcon(rule, life.classPath, -1)
		if slotPtr != nil {
			if ic := resolveIcon(rule, life.classPath, *slotPtr); ic != nil {
				icon = ic
			}
		}
		out = append(out, replay.AbilityInstance{
			ID:          fmt.Sprintf("%d_%d", life.guid, seq[life.guid]),
			Round:       rIdx,
			Slot:        slotPtr,
			Team:        teamPointer(teamAt, slotPtr, rIdx),
			ClassPath:   life.classPath,
			Name:        rule.Name,
			Category:    rule.Category,
			Shape:       rule.Shape,
			Color:       rule.Color,
			RadiusCm:    rule.RadiusCm,
			AbilitySlot: rule.AbilitySlot,
			IconPath:    icon,
			LOSOccluded: rule.LOSOccluded,
			SubtleRing:  rule.SubtleRing,
			SpawnMs:     life.openMs,
			CloseMs:     effClose,
			SpawnPos:    life.openPos,
			SpawnYaw:    life.openYaw,
			Tracks:      trackPts,
			WallPoints:  wallPts,
			Meta:        mergedMeta,
		})
		seq[life.guid]++
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SpawnMs < out[j].SpawnMs })

	out = attachFlightPaths(out)
	out = mergeWallProjectiles(out)
	out = mergeTripWires(out)
	return out
}

// mergeTripWires ports vlrr's Cypher Trapwire pairing: the primary wire and its
// SecondWire actor become one polyline ability, and the SecondWire instances are
// removed.
func mergeTripWires(abilities []replay.AbilityInstance) []replay.AbilityInstance {
	var secondWires []int
	for i := range abilities {
		if strings.Contains(abilities[i].ClassPath, "Gumshoe_4_TripWire_SecondWire") &&
			len(abilities[i].SpawnPos) > 0 {
			secondWires = append(secondWires, i)
		}
	}
	paired := make(map[int]bool, len(secondWires))
	for ai := range abilities {
		ab := &abilities[ai]
		if !strings.Contains(ab.ClassPath, "Gumshoe_4_TripWire_C") ||
			strings.Contains(ab.ClassPath, "SecondWire") || len(ab.SpawnPos) == 0 {
			continue
		}
		best := -1
		bestDT := int64(201)
		for _, si := range secondWires {
			sw := &abilities[si]
			if paired[si] || sw.Round != ab.Round {
				continue
			}
			if ab.Slot != nil && sw.Slot != nil && *ab.Slot != *sw.Slot {
				continue
			}
			if d := absI64(sw.SpawnMs - ab.SpawnMs); d < bestDT {
				bestDT = d
				best = si
			}
		}
		if best < 0 {
			continue
		}
		paired[best] = true
		sw := &abilities[best]
		ab.Shape = "polyline"
		ab.WallPoints = []replay.AbilityTrackPoint{
			{T: ab.SpawnMs, X: ab.SpawnPos[0], Y: ab.SpawnPos[1], Z: ab.SpawnPos[2]},
			{T: ab.SpawnMs, X: sw.SpawnPos[0], Y: sw.SpawnPos[1], Z: sw.SpawnPos[2]},
		}
		if sw.CloseMs != nil && ab.CloseMs != nil && *sw.CloseMs > *ab.CloseMs {
			ab.CloseMs = sw.CloseMs
		}
	}
	if len(paired) == 0 {
		return abilities
	}
	out := make([]replay.AbilityInstance, 0, len(abilities)-len(paired))
	for i := range abilities {
		if paired[i] {
			continue
		}
		out = append(out, abilities[i])
	}
	return out
}

func teamPointer(fn func(int, int) *string, slot *int, rIdx int) *string {
	if slot == nil {
		return nil
	}
	return fn(*slot, rIdx)
}

// attachFlightPaths ports vlrr's flight-path carry-over: the Haunt / Recon Bolt
// projectile path becomes the revealed area's flightPath.
func attachFlightPaths(abilities []replay.AbilityInstance) []replay.AbilityInstance {
	type pair struct{ revealTok, projTok string }
	pairs := []pair{
		{"LoSReveal_Source", "BountyHunter_Divebomb"},
		{"Hunter_Q_SonarBolt", "Hunter_Q_RevealBolt"},
	}
	for _, p := range pairs {
		var reveals, projs []int
		for i := range abilities {
			if strings.Contains(abilities[i].ClassPath, p.revealTok) && len(abilities[i].SpawnPos) > 0 {
				reveals = append(reveals, i)
			}
			if strings.Contains(abilities[i].ClassPath, p.projTok) {
				projs = append(projs, i)
			}
		}
		used := make(map[int]bool, len(projs))
		for _, ri := range reveals {
			rv := &abilities[ri]
			best := -1
			bestDist := 601.0
			for _, pi := range projs {
				pj := &abilities[pi]
				if used[pi] || pj.Round != rv.Round {
					continue
				}
				if rv.Slot != nil && pj.Slot != nil && *rv.Slot != *pj.Slot {
					continue
				}
				pjEnd := pj.SpawnMs
				if pj.CloseMs != nil {
					pjEnd = *pj.CloseMs
				}
				if !(pj.SpawnMs <= rv.SpawnMs && rv.SpawnMs <= pjEnd+1500) {
					continue
				}
				endXY, ok := flightEndPos(pj)
				if !ok {
					continue
				}
				d := math.Hypot(endXY[0]-rv.SpawnPos[0], endXY[1]-rv.SpawnPos[1])
				if d < bestDist {
					bestDist = d
					best = pi
				}
			}
			if best < 0 {
				continue
			}
			pj := &abilities[best]
			path := make([][]float64, 0, 32)
			if len(pj.SpawnPos) >= 2 && (len(pj.Tracks) == 0 ||
				math.Hypot(pj.SpawnPos[0]-pj.Tracks[0].X, pj.SpawnPos[1]-pj.Tracks[0].Y) > 20) {
				path = append(path, []float64{pj.SpawnPos[0], pj.SpawnPos[1]})
			}
			for _, tp := range pj.Tracks {
				path = append(path, []float64{tp.X, tp.Y})
			}
			path = append(path, []float64{rv.SpawnPos[0], rv.SpawnPos[1]})
			if len(path) < 2 {
				continue
			}
			if len(path) > 32 {
				step := float64(len(path)-1) / 31.0
				trimmed := make([][]float64, 0, 32)
				for i := 0; i < 32; i++ {
					trimmed = append(trimmed, path[int(math.Round(float64(i)*step))])
				}
				path = trimmed
			}
			used[best] = true
			if rv.Meta == nil {
				rv.Meta = map[string]any{}
			}
			rv.Meta["flightPath"] = path
			endMs := rv.SpawnMs
			if pj.CloseMs != nil {
				endMs = *pj.CloseMs
			}
			rv.Meta["flightEndMs"] = endMs
		}
	}
	return abilities
}

func flightEndPos(ab *replay.AbilityInstance) ([2]float64, bool) {
	if len(ab.Tracks) > 0 {
		last := ab.Tracks[len(ab.Tracks)-1]
		return [2]float64{last.X, last.Y}, true
	}
	if len(ab.SpawnPos) >= 2 {
		return [2]float64{ab.SpawnPos[0], ab.SpawnPos[1]}, true
	}
	return [2]float64{}, false
}

// mergeWallProjectiles ports vlrr's wall-manager fallback: a wall ability with
// no RPC wall points takes the trajectory of the wall projectile spawned within
// the same round.
func mergeWallProjectiles(abilities []replay.AbilityInstance) []replay.AbilityInstance {
	keywords := []string{"wall", "tunnel", "flamewall", "screen"}
	for ai := range abilities {
		ab := &abilities[ai]
		if ab.Shape != "wall" || len(ab.WallPoints) > 0 {
			continue
		}
		abDev := agentDevFromClass(ab.ClassPath)
		best := -1
		bestDT := int64(351)
		for ci := range abilities {
			if ci == ai {
				continue
			}
			cand := &abilities[ci]
			if len(cand.Tracks) < 2 || cand.Round != ab.Round {
				continue
			}
			low := strings.ToLower(cand.ClassPath)
			if !strings.Contains(low, "projectile_") {
				continue
			}
			matches := false
			for _, k := range keywords {
				if strings.Contains(low, k) {
					matches = true
					break
				}
			}
			if !matches {
				continue
			}
			if ab.Slot != nil && cand.Slot != nil && *ab.Slot != *cand.Slot {
				continue
			}
			if abDev != "" && agentDevFromClass(cand.ClassPath) != abDev {
				continue
			}
			dt := cand.SpawnMs - ab.SpawnMs
			if dt < 0 {
				dt = -dt
			}
			if dt < bestDT {
				bestDT = dt
				best = ci
			}
		}
		if best >= 0 {
			ab.WallPoints = append([]replay.AbilityTrackPoint(nil), abilities[best].Tracks...)
			if ab.Slot == nil && abilities[best].Slot != nil {
				ab.Slot = abilities[best].Slot
				ab.Team = abilities[best].Team
			}
		}
	}
	return abilities
}

// buildKnownMapDoors returns the static door definitions for mapURL, which the
// bundle always carries; dynamic door events are layered on in doors.go when
// the export has them.
func buildKnownMapDoors(mapURL string) []replay.MapDoor {
	specs := replay.KnownMapDoors(mapURL)
	if len(specs) == 0 {
		return nil
	}
	out := make([]replay.MapDoor, 0, len(specs))
	for id, sp := range specs {
		switches := make([]replay.DoorSwitchDef, 0, len(sp.Switches))
		for _, sw := range sp.Switches {
			switches = append(switches, replay.DoorSwitchDef{ID: sw.ID, Label: sw.Label, Pos: sw.Pos})
		}
		initial := "closed"
		if sp.Kind == "shutter" {
			initial = "open"
		}
		out = append(out, replay.MapDoor{
			ID:           "door_" + id,
			Kind:         sp.Kind,
			Name:         sp.Name,
			P1:           sp.P1,
			P2:           sp.P2,
			InitialState: initial,
			MaxHp:        sp.DefaultMaxHp,
			Switches:     switches,
			Events:       []replay.DoorStateEvent{},
			Presses:      []replay.DoorPressEvent{},
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
