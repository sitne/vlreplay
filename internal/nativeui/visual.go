package nativeui

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// The team strings a PlayerLiveState and a RoundDeath carry, as roleOf in
// src/lib/stateAtTime.ts writes them.
const (
	teamDefender = "defender"
	teamAttacker = "attacker"
)

// The shape and category names the renderer switches on (src/types/replay.ts,
// constants in internal/replay/events.go).
const (
	abilityKindCircle   = "circle"
	abilityKindWall     = "wall"
	abilityKindPolyline = "polyline"
	abilityKindWave     = "wave"
	abilityKindRect     = "rect"
)

// pileup of the WebView HUD's hp bar: hp, shield and overheal share one bar
// that is full at 150 points (src/components/TopHud.tsx: totalHp is capped
// there and the HP part is capped at 100).
const hudHPMax = 150

// playerVisual is one player's frame state in the form the HUD rows and the
// map icons want: resolved names, the hp tuple, the pose and, for a dead
// player, where they fell.
type playerVisual struct {
	present bool
	slot    int
	// team is "defender" or "attacker" for the round, as PlayerLiveState.Team.
	team string

	agentName string
	agentUUID string
	// subject is the player's stable identifier: the key SessionData.CustomNames
	// stores the player's custom display name under.
	subject string
	// label is the name the HUD shows: the replay's custom name when the
	// bundle or the session has one, else the agent name.
	label string

	hp, shield, overheal int
	alive                bool
	weapon               string
	// weaponRaw is the bundle's own weapon name, which the row's icon is
	// resolved against the weapons metadata: weapon is the shortened label the
	// row shows, so it can end in an ellipsis and would not match.
	weaponRaw              string
	magAmmo                int
	hasMagAmmo             bool
	money                  int
	ult                    int
	kills, deaths, assists int
	hasSpike               bool
	// effects is how many status effects are active (the map's effect dot);
	// effectLabels are their labels, as the player detail lists them.
	effects      int
	effectLabels []string
	// charges are the player's ability charges, as the player detail lists
	// them (id → charges).
	charges []replay.AbilityCharge

	x, y      float64
	yaw       float64
	poseValid bool
	crouching bool

	deathX, deathY float64
	hasDeath       bool
	// deathMs is when the player fell this round (the frame's timeline), and
	// hasDeathMs says the frame knew it.
	deathMs    int64
	hasDeathMs bool
}

// hpBarSegments returns the width fractions of the three parts of the HUD's
// hp bar, which is full at hudHPMax points of hp + shield + overheal. Values
// are clamped, so a frame with odd numbers never draws outside the bar.
func hpBarSegments(hp, shield, overheal int) (health, shields, bonus float32) {
	if hp < 0 {
		hp = 0
	}
	if shield < 0 {
		shield = 0
	}
	if overheal < 0 {
		overheal = 0
	}
	total := hp + shield + overheal
	scale := 1.0
	if total > hudHPMax {
		scale = float64(hudHPMax) / float64(total)
	}
	return float32(float64(hp)*scale) / hudHPMax,
		float32(float64(shield)*scale) / hudHPMax,
		float32(float64(overheal)*scale) / hudHPMax
}

// killMark is one death X on the map: where a player of this round fell and
// how long ago, which the renderer fades over twenty seconds.
type killMark struct {
	x, y  float64
	team  string
	ageMs float64
}

// killMarkAlpha is the WebView renderer's fade for the death crosses
// (renderer.ts, "Death X markers"): full for three seconds, then easing to
// 0.42 over twenty more.
func killMarkAlpha(ageMs float64) float64 {
	if ageMs <= 3000 {
		return 1
	}
	return math.Max(0.42, 1-(ageMs-3000)/20000)
}

// feedRow is one line of the kill feed.
type feedRow struct {
	killerName string
	victimName string
	killerTeam string
	victimTeam string
	// weapon is the weapon label the row shows when it has no icon;
	// weaponRaw is the bundle's own weapon name, which the icon resolution
	// (killfeed.go) matches against the weapons and abilities metadata.
	weapon    string
	weaponRaw string
	// spikeKill marks a kill the spike got: the row has no killer and draws the
	// spike glyph in its portrait's place, with a gold name, as KillFeed.tsx
	// does.
	spikeKill bool
	// killerAgentUUID and victimAgentUUID name the agents whose killfeed
	// portraits and ability icons the row draws.
	killerAgentUUID string
	victimAgentUUID string
	headshot        bool
	wallbang        bool
	// tMs is when the kill happened, on the replay timeline.
	tMs int64
}

// weaponName is the weapon name the row's icon resolves from: the bundle's own
// name when it has one, else the label (a hand-built row carries only one).
func (r *feedRow) weaponName() string {
	if r == nil {
		return ""
	}
	if strings.TrimSpace(r.weaponRaw) != "" {
		return r.weaponRaw
	}
	return r.weapon
}

// spikeVisual is the state of the spike marker drawn on the map.
type spikeVisual struct {
	visible bool
	status  string
	x, y    float64
	site    string
	// clock is the plant countdown, shown under the marker while planted.
	clock         string
	progress      float64
	progressKind  string
	blastRadiusCm float64
}

// abilityVisual is one live ability in the form the map draws it: a circle
// with a radius, a wall or polyline through world points, a wave or an
// oriented rectangle. Colors stay hex strings until painted. The identity and
// tooltip fields (id, name, owner, icon, close time) are what the icon badge
// (MAP-18) and the ability hover tooltip (HOV-2) read.
type abilityVisual struct {
	kind     string
	shape    string
	category string
	color    string
	team     string
	// id is the bundle's ability instance id, the key a hovered badge is
	// matched by (React hoveredAbilityId).
	id string
	// name is the ability's display name (the tooltip's title).
	name string
	// ownerLabel is the caster's custom name or agent name, the tooltip's
	// owner; ownerAgentUUID and abilitySlot resolve the icon asset when the
	// bundle carried no icon path.
	ownerLabel     string
	ownerAgentUUID string
	abilitySlot    string
	// iconPath is the bundle's icon asset path, and iconKey the cache key the
	// decoded badge bitmap is stored under (abilityart.go).
	iconPath string
	iconKey  string
	// hideBadge is the bundle's meta.hideBadge rendering hint.
	hideBadge bool
	// hasClose says the instance has a close time; closeIsRoundEnd marks the
	// close time a round end, which the tooltip does not show a countdown for.
	hasClose        bool
	closeMs         int64
	closeIsRoundEnd bool
	x, y            float64
	yaw             float64
	hasYaw          bool
	radiusCm        float64
	// losOccluded marks an ability the bundle declares a line-of-sight field
	// (a recon ability): the map draws its wall-clipped polygon instead of the
	// plain circle (MAP-13, los.go).
	losOccluded bool
	// subtleRing is the bundle's meta.subtleRing hint, which draws the WebView's
	// fainter ring and fill for a flash field.
	subtleRing bool
	// spawnMs is when the instance appeared, which the pulse field's expanding
	// ring animation measures its 1400 ms cycle from.
	spawnMs int64
	// corridorWidthCm is a wall's drawn corridor width in centimetres (the
	// Fast Lane style fill of MAP-8); 0 draws the plain wall stroke.
	corridorWidthCm float64
	// isViperWall marks a Toxic Screen style wall, which the WebView extends
	// 75 cm past both endpoints (MAP-8).
	isViperWall bool
	// points are world positions for a wall or a polyline.
	points    [][2]float64
	remaining float64
	widthCm   float64
	depthCm   float64
	// wakeCm is a wave's wake length, which places its badge behind the front.
	wakeCm float64
	// waveStyle and stopMs are a wave's rendering hints (MAP-9): the style
	// picks the intermediate ripple lines, and stopMs is when the wave stopped
	// advancing, after which it lingers at 78 % alpha, as renderer.ts draws it.
	waveStyle string
	hasStop   bool
	stopMs    int64
	// rectStyle is an oriented rectangle's style hint (MAP-10): "hazard" draws
	// the red hazard block, anything else the crystal barrier.
	rectStyle string
	// hasPos says the ability carried a position (ab.Pos). A wall or polyline
	// may carry none; every shape the point painters place needs one.
	hasPos bool
	// ownerSlot is the caster's player slot (-1 when the bundle does not say),
	// which the painters emphasize like a hover when the player is focused.
	ownerSlot int
	// tracks are the ability's sampled flight path up to the frame, already
	// clipped to the longest window the flight trail draws (MAP-15/16). spawnPos
	// is where the instance appeared and showTrail is the bundle's
	// meta.showTrail hint, which draws a trail for a point utility with fewer
	// than two tracks.
	tracks      []abilityTrack
	spawnPos    [2]float64
	hasSpawnPos bool
	showTrail   bool
	// steered is the bundle's meta.steered hint: a steered point utility draws
	// its yaw arrowhead like a drone (MAP-16).
	steered bool
	// flightPath and flightEndMs are a finished projectile's residual flight
	// path (meta.flightPath) and when its flight ended (meta.flightEndMs, or
	// its spawn time), which renderer.ts fades over 2.4 s (MAP-17).
	flightPath  [][2]float64
	flightEndMs int64
	hasFlight   bool
	// visionRangeCm and visionFovDeg are the ability's own vision cone
	// (meta.visionRangeCm / meta.visionFovDeg): a point utility casts it while
	// 視界表示 is on (MAP-16).
	visionRangeCm float64
	visionFovDeg  float64
}

// abilityTrack is one sampled point of an ability's flight path: the replay
// time and the world position, as replay.AbilityTrackPoint carries them.
type abilityTrack struct {
	t int64
	x float64
	y float64
}

// volumeVisual is one ground volume (molly, slow field, ...) as translucent
// world polygons, with the identity its centroid icon badge needs.
type volumeVisual struct {
	color          string
	team           string
	name           string
	category       string
	ownerAgentUUID string
	iconPath       string
	iconKey        string
	polygons       [][][2]float64
}

// doorSwitchVisual is one door switch as the hover tooltip names and locates
// it, and as the map paints its button, LED and press pulses (MAP-7).
type doorSwitchVisual struct {
	label string
	// id is the switch's own id, which the door's recent press names.
	id string
	x  float64
	y  float64
}

// doorPressVisual is a door's latest switch press: which switch, by whom, the
// action ("open"/"close"/"rotate") and how long ago, which the switch painters
// animate for 3.5 s and name in the attribution pill for 2.8 s (MAP-7).
type doorPressVisual struct {
	switchID string
	team     string
	action   string
	// actorLabel is the pressing player's resolved display name (empty when
	// the press names no slot).
	actorLabel string
	ageMs      float64
	durationMs float64
}

// doorVisual is one map door as the world segment between its jambs, with the
// state, hp and last actor the hover tooltip reports.
type doorVisual struct {
	x1, y1, x2, y2 float64
	id             string
	name           string
	kind           string
	state          string
	progress       float64
	// blocksVision marks a door that occludes the vision cones and the LOS
	// ability fields while it is closed (replay.LiveDoorState.BlocksVision).
	blocksVision bool
	hp, maxHp    float64
	hasHP        bool
	switches     []doorSwitchVisual
	// hasLastAction, lastActionSlot and lastActionTeam are the door's last
	// operator, and actorLabel their resolved display name.
	hasLastAction  bool
	lastActionSlot int
	lastActionTeam string
	actorLabel     string
	// hasCooldown and cooldownRemainingSec are a rotating door's countdown.
	hasCooldown          bool
	cooldownRemainingSec float64
	// switchOnCooldown is the bundle's SwitchOnCooldown flag: a rotating
	// switch draws its cooldown arc while it is set (MAP-7).
	switchOnCooldown bool
	// hasPress and press are the door's latest switch press, which the switch
	// painters pulse and the pill names.
	hasPress bool
	press    doorPressVisual
	// accent is the tooltip card's accent colour, derived from the acting team,
	// the door kind and its state.
	accent string
}

// shotVisual is one shot of the frame's 260 ms tracer window, in the form the
// map painter wants: the world origin and either a target position or a
// direction (renderer §7 falls back from target to direction).
type shotVisual struct {
	tMs              int64
	originX, originY float64
	dirX, dirY       float64
	hasDir           bool
	targetX, targetY float64
	hasTarget        bool
}

// frameVisual is everything the replay screen draws and lists at one frame,
// prepared once per view pass from a replay.FrameState so the Draw callbacks
// and the HUD widgets only read values. It is never nil after buildFrameVisual;
// an empty replay yields zero counts and empty lists.
type frameVisual struct {
	tMs int64
	// players is indexed by player slot.
	players [10]playerVisual
	// order is the slots present in the frame, defenders first and then
	// attackers, each by slot, as the WebView HUD lists the two teams.
	order []int

	marks []killMark
	feed  []feedRow
	spike spikeVisual

	abilities []abilityVisual
	volumes   []volumeVisual
	doors     []doorVisual

	// The four ported WebView layers. shots are built with the visual (they
	// come from the frame state alone); cones and trails are added after it by
	// buildFrameLayers, which needs the map art and the pose source.
	shots  []shotVisual
	cones  []visionCone
	trails []trailLine

	// losFields holds each ability's raw-UV LOS field polygon (a nil entry for
	// an ability without one). It needs the map's wall mask and the frame's
	// closed doors, which buildFrameVisual does not receive, so it is built
	// lazily once per prepared frame by ensureLOSFields (los.go) and kept in
	// raw UV space so a map rotation costs no rebuild.
	losFields [][]mapUV
	losMask   *wallMask
	losBuilt  bool
	// abilityCones holds each point utility's own raw-UV vision cone (MAP-16,
	// a nil entry for an ability without one), built lazily by
	// ensureAbilityCones (abilityfx.go) for the same reason as losFields: the
	// fan needs the wall mask and the frame's closed doors. abilityConesMask
	// remembers which mask the fan was cast with, so a 壁遮蔽 change rebuilds.
	abilityCones      [][]mapUV
	abilityConesMask  *wallMask
	abilityConesBuilt bool
}

// buildFrameVisual maps a frame state to the visual data. customNames are the
// bundle's DefaultCustomNames (v2t rosters); they are nil for vlrr bundles,
// whose players already carry their names.
func buildFrameVisual(frame *replay.FrameState, customNames map[string]string) *frameVisual {
	v := &frameVisual{}
	if frame == nil {
		return v
	}
	v.tMs = frame.TMs

	for i := range frame.Players {
		ps := &frame.Players[i]
		slot := ps.Player.Slot
		if slot < 0 || slot >= len(v.players) {
			continue
		}
		label := strings.TrimSpace(customNames[ps.Player.Subject])
		if label == "" {
			label = strings.TrimSpace(ps.Player.AgentName)
		}
		if label == "" {
			label = strings.TrimSpace(ps.Player.DeveloperName)
		}
		if label == "" {
			label = "P" + strconv.Itoa(slot+1)
		}
		pv := playerVisual{
			present:   true,
			slot:      slot,
			team:      ps.Team,
			agentName: strings.TrimSpace(ps.Player.AgentName),
			agentUUID: ps.Player.AgentUUID,
			subject:   strings.TrimSpace(ps.Player.Subject),
			label:     label,
			hp:        ps.Hp,
			shield:    ps.Shield,
			overheal:  ps.Overheal,
			alive:     ps.Alive,
			weapon:    weaponLabel(ps.Weapon),
			weaponRaw: strings.TrimSpace(ps.Weapon),
			money:     ps.Money,
			ult:       ps.UltPoints,
			kills:     ps.Kills,
			deaths:    ps.Deaths,
			assists:   ps.Assists,
			hasSpike:  ps.HasSpike,
			effects:   len(ps.Effects),
			x:         ps.Pose.X,
			y:         ps.Pose.Y,
			yaw:       ps.Pose.Yaw,
			crouching: ps.Pose.Crouching,
		}
		if ps.MagAmmo != nil {
			pv.magAmmo, pv.hasMagAmmo = *ps.MagAmmo, true
		}
		if len(ps.AbilityCharges) > 0 {
			pv.charges = append([]replay.AbilityCharge(nil), ps.AbilityCharges...)
		}
		for i := range ps.Effects {
			effect := &ps.Effects[i]
			effectLabel := strings.TrimSpace(effect.Label)
			if effectLabel == "" {
				effectLabel = strings.TrimSpace(effect.Kind)
			}
			if effectLabel == "" {
				continue
			}
			pv.effectLabels = append(pv.effectLabels, effectLabel)
		}
		// A pose is usable when the source had a sample at all and the
		// position is finite: a broken bundle may carry NaN or an infinite
		// coordinate that would poison the transform.
		pv.poseValid = ps.Pose.Valid && finite(ps.Pose.X) && finite(ps.Pose.Y) && finite(ps.Pose.Yaw)
		if len(ps.DeathPos) >= 2 && finite(ps.DeathPos[0]) && finite(ps.DeathPos[1]) {
			pv.deathX, pv.deathY, pv.hasDeath = ps.DeathPos[0], ps.DeathPos[1], true
		}
		if pv.agentName == "" {
			pv.agentName = pv.label
		}
		v.players[slot] = pv
	}
	for slot := range v.players {
		if v.players[slot].present {
			v.order = append(v.order, slot)
		}
	}
	// Defenders first, then attackers, each team by slot: the HUD reads
	// top-down as the map does (defenders at the top).
	rank := func(slot int) int {
		if v.players[slot].team == teamAttacker {
			return 1
		}
		return 0
	}
	sort.SliceStable(v.order, func(i, j int) bool {
		a, b := v.order[i], v.order[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		return a < b
	})

	for i := range frame.RoundDeaths {
		d := &frame.RoundDeaths[i]
		if !finite(d.X) || !finite(d.Y) {
			continue
		}
		age := float64(frame.TMs - d.T)
		if age < 0 {
			age = 0
		}
		v.marks = append(v.marks, killMark{x: d.X, y: d.Y, team: d.Team, ageMs: age})
		// The player's own death time, for the player detail dialog: a round
		// has at most one death per slot, so the latest entry wins.
		if d.Slot >= 0 && d.Slot < len(v.players) && d.T <= frame.TMs {
			v.players[d.Slot].deathMs = d.T
			v.players[d.Slot].hasDeathMs = true
		}
	}

	// RecentKills is the engine's kill feed window (the last five kills within
	// 6.5 s), newest first, exactly the list the WebView kill feed renders.
	for i := range frame.RecentKills {
		k := &frame.RecentKills[i]
		row := feedRow{
			killerName: "スパイク",
			victimName: v.labelAt(k.VictimSlot),
			killerTeam: "",
			victimTeam: v.teamAt(k.VictimSlot),
			weapon:     weaponLabel(k.Weapon),
			weaponRaw:  k.Weapon,
			spikeKill:  true,
			headshot:   k.Headshot,
			wallbang:   k.Wallbang,
			tMs:        k.T,
		}
		if k.VictimSlot >= 0 && k.VictimSlot < len(v.players) {
			row.victimAgentUUID = v.players[k.VictimSlot].agentUUID
		}
		if k.KillerSlot != nil && *k.KillerSlot >= 0 && *k.KillerSlot < len(v.players) &&
			v.players[*k.KillerSlot].present {
			row.killerName = v.players[*k.KillerSlot].label
			row.killerTeam = v.players[*k.KillerSlot].team
			row.killerAgentUUID = v.players[*k.KillerSlot].agentUUID
			row.spikeKill = false
		}
		v.feed = append(v.feed, row)
	}

	v.spike = buildSpikeVisual(frame)
	v.abilities = buildAbilityVisuals(frame, customNames)
	v.volumes = buildVolumeVisuals(frame)
	v.doors = buildDoorVisuals(frame, customNames)
	v.shots = buildShotVisuals(frame)
	return v
}

// buildShotVisuals maps the frame's recent shots to tracer geometry, copying
// renderer §7's fallbacks: a shot keeps its target when it has one and its
// direction otherwise; a shot with neither cannot be drawn and is dropped.
func buildShotVisuals(frame *replay.FrameState) []shotVisual {
	if len(frame.RecentShots) == 0 {
		return nil
	}
	out := make([]shotVisual, 0, len(frame.RecentShots))
	for i := range frame.RecentShots {
		shot := &frame.RecentShots[i]
		if len(shot.Origin) < 2 || !finite(shot.Origin[0]) || !finite(shot.Origin[1]) {
			continue
		}
		sv := shotVisual{tMs: shot.T, originX: shot.Origin[0], originY: shot.Origin[1]}
		if len(shot.Dir) >= 2 && finite(shot.Dir[0]) && finite(shot.Dir[1]) {
			sv.dirX, sv.dirY, sv.hasDir = shot.Dir[0], shot.Dir[1], true
		}
		if len(shot.Target) >= 2 && finite(shot.Target[0]) && finite(shot.Target[1]) {
			sv.targetX, sv.targetY, sv.hasTarget = shot.Target[0], shot.Target[1], true
		}
		if !sv.hasTarget && !sv.hasDir {
			continue
		}
		out = append(out, sv)
	}
	return out
}

// labelAt returns the HUD name of a slot, or "?" when the frame has no such
// player.
func (v *frameVisual) labelAt(slot int) string {
	if slot >= 0 && slot < len(v.players) && v.players[slot].present {
		return v.players[slot].label
	}
	return "?"
}

// teamAt returns a slot's team, or "" when the player is unknown.
func (v *frameVisual) teamAt(slot int) string {
	if slot >= 0 && slot < len(v.players) && v.players[slot].present {
		return v.players[slot].team
	}
	return ""
}

// defenders and attackers list the frame's slots by team, for the HUD.
func (v *frameVisual) defenders() []int { return v.slotsOfTeam(teamDefender) }
func (v *frameVisual) attackers() []int { return v.slotsOfTeam(teamAttacker) }

func (v *frameVisual) slotsOfTeam(team string) []int {
	var out []int
	for _, slot := range v.order {
		if v.players[slot].team == team {
			out = append(out, slot)
		}
	}
	return out
}

// buildSpikeVisual maps the spike state to its map marker: planted, defused,
// exploded and dropped spikes have a position to draw; a carried one is shown
// on its carrier's icon instead.
func buildSpikeVisual(frame *replay.FrameState) spikeVisual {
	st := &frame.Spike
	sp := spikeVisual{
		status:        st.Status,
		progressKind:  "",
		blastRadiusCm: 3150,
	}
	if st.Site != nil {
		sp.site = strings.TrimSpace(*st.Site)
	}
	switch st.Status {
	case replay.SpikeStatusPlanted, replay.SpikeStatusDefused,
		replay.SpikeStatusExploded, replay.SpikeStatusDropped:
		if len(st.Pos) >= 2 && finite(st.Pos[0]) && finite(st.Pos[1]) {
			sp.visible = true
			sp.x, sp.y = st.Pos[0], st.Pos[1]
		}
	}
	if st.Status == replay.SpikeStatusPlanted {
		sp.clock = frame.ClockText
	}
	if st.ActiveProgress != nil {
		sp.progress = clamp01(st.ActiveProgress.Progress)
		sp.progressKind = st.ActiveProgress.Kind
	}
	return sp
}

// buildAbilityVisuals maps the live abilities to simple paint shapes: a wall
// or polyline through its points, a wave or oriented rectangle from its yaw,
// and a circle from its radius for everything else. It also resolves the
// identity the icon badge (MAP-18) and the hover tooltip (HOV-2) need: the
// instance id and name, its caster's display name and agent, the icon asset
// path (and the cache key decoded art is stored under) and its close time.
//
// The bundle's free-form rendering hints (meta) are read here too, because the
// painters never touch a bundle: the point utilities' own vision cone and
// flight trail (MAP-16), a projectile's residual flight path (MAP-17), a wave's
// wake style and linger point (MAP-9) and an oriented rectangle's style
// (MAP-10). The player vision cones and their wall occlusion are built
// separately (layers.go, vision.go); an ability's cone is built lazily per
// prepared frame by ensureAbilityCones (abilityfx.go).
func buildAbilityVisuals(frame *replay.FrameState, customNames map[string]string) []abilityVisual {
	if len(frame.ActiveAbilities) == 0 {
		return nil
	}
	out := make([]abilityVisual, 0, len(frame.ActiveAbilities))
	for i := range frame.ActiveAbilities {
		ab := &frame.ActiveAbilities[i]
		inst := &ab.Instance
		av := abilityVisual{
			kind:      abilityKindCircle,
			shape:     inst.Shape,
			id:        inst.ID,
			name:      strings.TrimSpace(inst.Name),
			color:     inst.Color,
			radiusCm:  inst.RadiusCm,
			remaining: clamp01(ab.RemainingFrac),
			category:  inst.Category,
			hideBadge: metaBool(inst.Meta, "hideBadge"),
			// The LOS field, pulse and corridor data the map painters read
			// (los.go, draw.go): the bundle's own rendering hints.
			losOccluded: inst.LOSOccluded,
			subtleRing:  inst.SubtleRing,
			spawnMs:     inst.SpawnMs,
			ownerSlot:   -1,
			// MAP-16's point-utility vision cone and steered arrow, and the
			// wave/rect styles (MAP-9, MAP-10).
			visionRangeCm: metaNumber(inst.Meta, "visionRangeCm"),
			visionFovDeg:  metaNumber(inst.Meta, "visionFovDeg"),
			showTrail:     metaBool(inst.Meta, "showTrail"),
			steered:       metaBool(inst.Meta, "steered"),
			rectStyle:     metaString(inst.Meta, "rectStyle"),
			waveStyle:     metaString(inst.Meta, "waveStyle"),
		}
		if stopMs, ok := metaOptionalNumber(inst.Meta, "stopMs"); ok {
			av.hasStop, av.stopMs = true, int64(stopMs)
		}
		if inst.Team != nil {
			av.team = *inst.Team
		}
		if inst.Slot != nil {
			av.ownerSlot = *inst.Slot
		}
		if owner := framePlayerBySlot(frame, inst.Slot); owner != nil {
			av.ownerAgentUUID = owner.Player.AgentUUID
			av.ownerLabel = ownerDisplayName(owner, customNames)
		}
		if inst.AbilitySlot != nil {
			av.abilitySlot = strings.TrimSpace(*inst.AbilitySlot)
		}
		if inst.IconPath != nil {
			av.iconPath = strings.TrimSpace(*inst.IconPath)
		}
		av.iconKey = abilityArtKey(av.iconPath, av.ownerAgentUUID, av.abilitySlot, av.name)
		if inst.CloseMs != nil {
			av.hasClose = true
			av.closeMs = *inst.CloseMs
			av.closeIsRoundEnd = frame.Round.EndMs == *inst.CloseMs
		}
		if len(ab.Pos) >= 2 && finite(ab.Pos[0]) && finite(ab.Pos[1]) {
			av.x, av.y, av.hasPos = ab.Pos[0], ab.Pos[1], true
		} else if !(inst.Shape == replay.ShapeWall || inst.Shape == replay.ShapePolyline) {
			// A shape with no position and no points cannot be placed.
			continue
		}
		if ab.Yaw != nil && finite(*ab.Yaw) {
			av.yaw, av.hasYaw = *ab.Yaw, true
		} else if inst.SpawnYaw != nil && finite(*inst.SpawnYaw) {
			av.yaw, av.hasYaw = *inst.SpawnYaw, true
		}
		// The flight trail's data (MAP-15/16): the tracks inside the longest
		// window any trail draws, the spawn position and the residual path.
		av.tracks = abilityFlightTracks(inst, frame.TMs)
		if len(inst.SpawnPos) >= 2 && finite(inst.SpawnPos[0]) && finite(inst.SpawnPos[1]) {
			av.spawnPos, av.hasSpawnPos = [2]float64{inst.SpawnPos[0], inst.SpawnPos[1]}, true
		}
		if path, ok := metaPointList(inst.Meta, "flightPath"); ok && len(path) >= 2 {
			av.flightPath, av.hasFlight = path, true
			av.flightEndMs = inst.SpawnMs
			if end, ok := metaOptionalNumber(inst.Meta, "flightEndMs"); ok {
				av.flightEndMs = int64(end)
			}
		}

		switch inst.Shape {
		case replay.ShapeWall, replay.ShapePolyline:
			points := wallVisualPoints(ab, frame.TMs)
			if len(points) >= 2 {
				av.kind = abilityKindWall
				if inst.Shape == replay.ShapePolyline {
					av.kind = abilityKindPolyline
				}
				if inst.Shape == replay.ShapeWall {
					// MAP-8's wall dressing: the Toxic Screen end extension
					// and the Fast Lane corridor fill.
					av.isViperWall = isViperScreenWall(inst)
					av.corridorWidthCm = metaNumber(inst.Meta, "corridorWidthCm")
				}
				av.points = points
				out = append(out, av)
				continue
			}
			// A wall with fewer than two points is drawn as its circle.
			av.kind = abilityKindCircle
		case replay.ShapeWave:
			av.kind = abilityKindWave
			av.widthCm = metaNumber(inst.Meta, "widthCm")
			if av.widthCm <= 0 {
				av.widthCm = math.Max(200, inst.RadiusCm*2)
			}
			av.wakeCm = metaNumber(inst.Meta, "wakeCm")
			if av.wakeCm <= 0 {
				av.wakeCm = 400
			}
			out = append(out, av)
			continue
		case replay.ShapeRect:
			av.kind = abilityKindRect
			av.widthCm = metaNumber(inst.Meta, "widthCm")
			if av.widthCm <= 0 {
				av.widthCm = 256
			}
			av.depthCm = metaNumber(inst.Meta, "depthCm")
			if av.depthCm <= 0 {
				av.depthCm = 110
			}
			out = append(out, av)
			continue
		}
		out = append(out, av)
	}
	return out
}

// abilityTrailWindowMs is how much of an ability's track history the flight
// trail draws: renderer.ts's 12 s for a drone and 5 s for every other ability.
func abilityTrailWindowMs(category string) float64 {
	if category == replay.CategoryDrone {
		return 12000
	}
	return 5000
}

// abilityFlightTracks copies an ability's sampled tracks up to tMs, inside the
// longest window a flight trail draws. Broken samples (non-finite or in the
// future) are skipped; the copy keeps the painter away from the bundle.
func abilityFlightTracks(inst *replay.AbilityInstance, tMs int64) []abilityTrack {
	if inst == nil || len(inst.Tracks) == 0 {
		return nil
	}
	window := abilityTrailWindowMs(inst.Category)
	var out []abilityTrack
	for i := range inst.Tracks {
		track := &inst.Tracks[i]
		if !finite(track.X) || !finite(track.Y) || track.T > tMs {
			continue
		}
		if float64(tMs-track.T) > window {
			continue
		}
		out = append(out, abilityTrack{t: track.T, x: track.X, y: track.Y})
	}
	return out
}

// framePlayerBySlot finds a frame's player state for a slot, or nil when the
// frame has no such player (or the ability has no caster slot).
func framePlayerBySlot(frame *replay.FrameState, slot *int) *replay.PlayerLiveState {
	if frame == nil || slot == nil {
		return nil
	}
	for i := range frame.Players {
		if frame.Players[i].Player.Slot == *slot {
			return &frame.Players[i]
		}
	}
	return nil
}

// ownerDisplayName is the name a tooltip shows for an ability caster or a door
// operator: the custom name when one is set, else the agent name, as
// hoverTargets.ts resolves ownerLabel.
func ownerDisplayName(ps *replay.PlayerLiveState, customNames map[string]string) string {
	if ps == nil {
		return ""
	}
	if name := strings.TrimSpace(customNames[ps.Player.Subject]); name != "" {
		return name
	}
	return strings.TrimSpace(ps.Player.AgentName)
}

// isViperScreenWall reports whether a wall is a Toxic Screen style wall, which
// renderer.ts's 4a pass extends 75 cm past both endpoints: the name matches, or
// the class path is the smoke screen / toxic screen class.
func isViperScreenWall(inst *replay.AbilityInstance) bool {
	if inst == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(inst.Name), "Toxic Screen") {
		return true
	}
	classPath := inst.ClassPath
	return strings.Contains(classPath, "SmokeScreen") || strings.Contains(classPath, "ToxicScreen")
}

// wallVisualPoints collects a wall's drawn points: its exposed wall points
// first, then the track points up to the frame, as the WebView renderer falls
// back from wallPoints to tracks.
func wallVisualPoints(ab *replay.ActiveAbilityState, tMs int64) [][2]float64 {
	var points [][2]float64
	for _, wp := range ab.WallPoints {
		if len(wp) < 2 || !finite(wp[0]) || !finite(wp[1]) {
			continue
		}
		points = append(points, [2]float64{wp[0], wp[1]})
	}
	if len(points) >= 2 {
		return points
	}
	for i := range ab.Instance.Tracks {
		track := &ab.Instance.Tracks[i]
		if track.T > tMs || !finite(track.X) || !finite(track.Y) {
			continue
		}
		points = append(points, [2]float64{track.X, track.Y})
	}
	return points
}

// buildVolumeVisuals maps ground volumes to world polygons, skipping polygons
// that cannot be filled.
func buildVolumeVisuals(frame *replay.FrameState) []volumeVisual {
	if len(frame.ActiveGroundVolumes) == 0 {
		return nil
	}
	out := make([]volumeVisual, 0, len(frame.ActiveGroundVolumes))
	for i := range frame.ActiveGroundVolumes {
		gv := &frame.ActiveGroundVolumes[i]
		vv := volumeVisual{
			color:    gv.Instance.Color,
			name:     strings.TrimSpace(gv.Instance.Name),
			category: gv.Instance.Category,
		}
		if gv.Instance.Team != nil {
			vv.team = *gv.Instance.Team
		}
		if gv.Instance.IconPath != nil {
			vv.iconPath = strings.TrimSpace(*gv.Instance.IconPath)
		}
		slot := ""
		if gv.Instance.AbilitySlot != nil {
			slot = strings.TrimSpace(*gv.Instance.AbilitySlot)
		}
		ownerAgent := ""
		if owner := framePlayerBySlot(frame, gv.Instance.Slot); owner != nil {
			ownerAgent = owner.Player.AgentUUID
		}
		vv.ownerAgentUUID = ownerAgent
		vv.iconKey = abilityArtKey(vv.iconPath, ownerAgent, slot, vv.name)
		for _, poly := range gv.Polygons {
			points := make([][2]float64, 0, len(poly))
			for _, pt := range poly {
				if len(pt) < 2 || !finite(pt[0]) || !finite(pt[1]) {
					continue
				}
				points = append(points, [2]float64{pt[0], pt[1]})
			}
			if len(points) >= 3 {
				vv.polygons = append(vv.polygons, points)
			}
		}
		if len(vv.polygons) > 0 {
			out = append(out, vv)
		}
	}
	return out
}

// buildDoorVisuals maps the round's doors to segments the map draws, with the
// name, switches and last actor the hover tooltip (HOV-4) reports, and the
// latest switch press the door painters animate (MAP-7).
func buildDoorVisuals(frame *replay.FrameState, customNames map[string]string) []doorVisual {
	if len(frame.ActiveDoors) == 0 {
		return nil
	}
	out := make([]doorVisual, 0, len(frame.ActiveDoors))
	for i := range frame.ActiveDoors {
		door := &frame.ActiveDoors[i]
		if len(door.P1) < 2 || len(door.P2) < 2 {
			continue
		}
		if !finite(door.P1[0]) || !finite(door.P1[1]) || !finite(door.P2[0]) || !finite(door.P2[1]) {
			continue
		}
		dv := doorVisual{
			x1:               door.P1[0],
			y1:               door.P1[1],
			x2:               door.P2[0],
			y2:               door.P2[1],
			id:               door.ID,
			name:             strings.TrimSpace(door.Name),
			kind:             door.Kind,
			state:            door.State,
			progress:         clamp01(door.Progress),
			blocksVision:     door.BlocksVision,
			switchOnCooldown: door.SwitchOnCooldown,
		}
		if door.Hp != nil && door.MaxHp != nil && *door.MaxHp > 0 {
			dv.hp, dv.maxHp, dv.hasHP = *door.Hp, *door.MaxHp, true
		}
		for _, sw := range door.Switches {
			if len(sw.Pos) < 2 || !finite(sw.Pos[0]) || !finite(sw.Pos[1]) {
				continue
			}
			dv.switches = append(dv.switches, doorSwitchVisual{
				label: strings.TrimSpace(sw.Label),
				id:    strings.TrimSpace(sw.ID),
				x:     sw.Pos[0],
				y:     sw.Pos[1],
			})
		}
		if door.LastActionSlot != nil {
			dv.hasLastAction = true
			dv.lastActionSlot = *door.LastActionSlot
			if actor := framePlayerBySlot(frame, door.LastActionSlot); actor != nil {
				dv.actorLabel = ownerDisplayName(actor, customNames)
			}
		}
		if door.LastActionTeam != nil {
			dv.lastActionTeam = *door.LastActionTeam
		}
		if door.CooldownRemainingSec != nil && finite(*door.CooldownRemainingSec) {
			dv.hasCooldown = true
			dv.cooldownRemainingSec = *door.CooldownRemainingSec
		}
		if door.RecentPress != nil && door.RecentPressAgeMs != nil && finite(*door.RecentPressAgeMs) {
			dv.hasPress = true
			dv.press = doorPressVisual{
				switchID:   strings.TrimSpace(door.RecentPress.SwitchID),
				action:     door.RecentPress.Action,
				ageMs:      math.Max(0, *door.RecentPressAgeMs),
				durationMs: float64(door.RecentPress.DurationMs),
			}
			if door.RecentPress.Team != nil {
				dv.press.team = *door.RecentPress.Team
			}
			if actor := framePlayerBySlot(frame, door.RecentPress.Slot); actor != nil {
				dv.press.actorLabel = ownerDisplayName(actor, customNames)
			}
		}
		dv.accent = doorAccent(&dv)
		out = append(out, dv)
	}
	return out
}

// doorAccent is the tooltip card's accent: the acting team's colour, else a
// rotating door's warning amber, a destroyed door's red and the app accent,
// as hoverTargets.ts picks a door accent.
func doorAccent(door *doorVisual) string {
	switch door.lastActionTeam {
	case teamDefender:
		return colorDefender
	case teamAttacker:
		return colorAttacker
	}
	if door.kind == replay.DoorKindRotating {
		return colorWarn
	}
	if door.state == replay.DoorStateDestroyed {
		return colorDanger
	}
	return colorAccent
}

// weaponLabel is the short weapon name the HUD and the kill feed show.
func weaponLabel(weapon string) string {
	w := strings.TrimSpace(weapon)
	if w == "" {
		return "✦"
	}
	runes := []rune(w)
	if len(runes) > 14 {
		return string(runes[:13]) + "…"
	}
	return w
}

// metaNumber reads a numeric rendering hint from an ability's meta map. JSON
// numbers decode as float64; nil and other types read as 0.
func metaNumber(meta map[string]any, key string) float64 {
	if meta == nil {
		return 0
	}
	switch value := meta[key].(type) {
	case float64:
		if finite(value) {
			return value
		}
	case float32:
		if finite(float64(value)) {
			return float64(value)
		}
	case int:
		return float64(value)
	case int64:
		return float64(value)
	}
	return 0
}

// metaBool reads a boolean rendering hint from an ability's meta map; a
// missing or non-boolean value reads as false.
func metaBool(meta map[string]any, key string) bool {
	if meta == nil {
		return false
	}
	value, _ := meta[key].(bool)
	return value
}

// metaString reads a string rendering hint from an ability's meta map; a
// missing or non-string value reads as "".
func metaString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	value, _ := meta[key].(string)
	return strings.TrimSpace(value)
}

// metaOptionalNumber reads a numeric rendering hint and reports whether the
// bundle carried one at all. Unlike metaNumber it keeps a legitimate zero
// (stopMs at the round start, flightEndMs at t=0) apart from a missing key.
func metaOptionalNumber(meta map[string]any, key string) (float64, bool) {
	if meta == nil {
		return 0, false
	}
	switch value := meta[key].(type) {
	case float64:
		return value, finite(value)
	case float32:
		return float64(value), finite(float64(value))
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	}
	return 0, false
}

// metaPointList reads a world-position list rendering hint, as
// meta.flightPath is: a JSON array of [x, y] pairs. A missing, malformed or
// partially non-finite list yields false, so a broken bundle cannot paint a
// path of NaNs.
func metaPointList(meta map[string]any, key string) ([][2]float64, bool) {
	if meta == nil {
		return nil, false
	}
	raw, ok := meta[key].([]any)
	if !ok || len(raw) == 0 {
		return nil, false
	}
	out := make([][2]float64, 0, len(raw))
	for _, entry := range raw {
		pair, ok := entry.([]any)
		if !ok || len(pair) < 2 {
			return nil, false
		}
		x, okX := pair[0].(float64)
		y, okY := pair[1].(float64)
		if !okX || !okY || !finite(x) || !finite(y) {
			return nil, false
		}
		out = append(out, [2]float64{x, y})
	}
	return out, true
}

// finite reports whether v can be used in a coordinate.
func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// clamp01 clamps v into 0..1, mapping NaN to 0.
func clamp01(v float64) float64 {
	if !finite(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
