// Event and timeline types shared by vlrr bundles and the v2t adapter.
//
// They mirror src/types/replay.ts one-for-one, including the JSON tags, so a
// vlrr replay.json decodes straight into them and a v2t ReplayDocument can be
// adapted into the same shape. All times are milliseconds on the replay's
// global timeline unless a comment says otherwise, as in the TypeScript app.
package replay

// KillEvent mirrors KillEvent in src/types/replay.ts.
type KillEvent struct {
	T             int64     `json:"t"`
	Round         int       `json:"round"`
	KillerSlot    *int      `json:"killerSlot"`
	VictimSlot    int       `json:"victimSlot"`
	AssisterSlots []int     `json:"assisterSlots"`
	Weapon        string    `json:"weapon"`
	Headshot      bool      `json:"headshot"`
	Wallbang      bool      `json:"wallbang"`
	KillerPos     []float64 `json:"killerPos"`
	VictimPos     []float64 `json:"victimPos"`
	Multikill     int       `json:"multikill"`
}

// DamageEvent mirrors DamageEvent in src/types/replay.ts.
type DamageEvent struct {
	T            int64     `json:"t"`
	Round        int       `json:"round"`
	AttackerSlot *int      `json:"attackerSlot"`
	VictimSlot   *int      `json:"victimSlot"`
	Damage       float64   `json:"damage"`
	Weapon       string    `json:"weapon"`
	Region       string    `json:"region"`
	Wallbang     bool      `json:"wallbang"`
	Origin       []float64 `json:"origin"`
	Impact       []float64 `json:"impact"`
}

// ShotEvent mirrors ShotEvent in src/types/replay.ts. Origin is a
// three-element world position; Dir and Target are nullable.
type ShotEvent struct {
	T      int64     `json:"t"`
	Round  int       `json:"round"`
	Slot   int       `json:"slot"`
	Weapon string    `json:"weapon"`
	Origin []float64 `json:"origin"`
	Dir    []float64 `json:"dir"`
	Target []float64 `json:"target"`
}

// HpSnapshot mirrors HpSnapshot in src/types/replay.ts: a player's health,
// shield and overheal as of tMs.
type HpSnapshot struct {
	T        int64 `json:"t"`
	Slot     int   `json:"slot"`
	Hp       int   `json:"hp"`
	Shield   int   `json:"shield"`
	Overheal int   `json:"overheal"`
	Alive    bool  `json:"alive"`
}

// WeaponChange mirrors WeaponChange in src/types/replay.ts.
type WeaponChange struct {
	T      int64  `json:"t"`
	Slot   int    `json:"slot"`
	Weapon string `json:"weapon"`
}

// AmmoChange mirrors AmmoChange in src/types/replay.ts.
type AmmoChange struct {
	T    int64 `json:"t"`
	Slot int   `json:"slot"`
	Mag  int   `json:"mag"`
}

// EconomyChange mirrors EconomyChange in src/types/replay.ts.
type EconomyChange struct {
	T         int64 `json:"t"`
	Slot      int   `json:"slot"`
	Money     int   `json:"money"`
	UltPoints int   `json:"ultPoints"`
}

// AbilityCharge is one ability's charge count, as V2tAbilityCharge in
// src/types/replay.ts and the nested charges of AbilityChargeChange.
type AbilityCharge struct {
	ID      string `json:"id"`
	Charges int    `json:"charges"`
}

// AbilityChargeChange mirrors AbilityChargeChange in src/types/replay.ts.
type AbilityChargeChange struct {
	T       int64           `json:"t"`
	Slot    int             `json:"slot"`
	Charges []AbilityCharge `json:"charges"`
}

// AbilityTrackPoint mirrors AbilityTrackPoint in src/types/replay.ts.
type AbilityTrackPoint struct {
	T   int64    `json:"t"`
	X   float64  `json:"x"`
	Y   float64  `json:"y"`
	Z   float64  `json:"z"`
	Yaw *float64 `json:"yaw"`
}

// Ability instance categories, as AbilityCategory in src/types/replay.ts.
const (
	CategorySmoke      = "smoke"
	CategoryWall       = "wall"
	CategoryMolly      = "molly"
	CategorySlow       = "slow"
	CategoryFlash      = "flash"
	CategoryRecon      = "recon"
	CategoryTrap       = "trap"
	CategoryStar       = "star"
	CategoryTurret     = "turret"
	CategoryDrone      = "drone"
	CategoryProjectile = "projectile"
	CategoryUlt        = "ult"
	CategoryOrb        = "orb"
	CategoryOther      = "other"
)

// Ability shapes, as AbilityInstance.shape in src/types/replay.ts.
const (
	ShapeCircle   = "circle"
	ShapeWall     = "wall"
	ShapePolyline = "polyline"
	ShapePoint    = "point"
	ShapeCone     = "cone"
	ShapePulse    = "pulse"
	ShapeWave     = "wave"
	ShapeRect     = "rect"
)

// AbilityInstance mirrors AbilityInstance in src/types/replay.ts. Meta is the
// free-form per-ability rendering metadata the vlrr producer attaches (for
// example hideBadge, flightPath, visionRangeCm); the native renderer reads it
// from here until it has its own typed fields.
type AbilityInstance struct {
	ID          string              `json:"id"`
	Round       int                 `json:"round"`
	Slot        *int                `json:"slot"`
	Team        *string             `json:"team"`
	ClassPath   string              `json:"classPath"`
	Name        string              `json:"name"`
	Category    string              `json:"category"`
	Shape       string              `json:"shape"`
	Color       string              `json:"color"`
	RadiusCm    float64             `json:"radiusCm"`
	AbilitySlot *string             `json:"abilitySlot"`
	IconPath    *string             `json:"iconPath"`
	LOSOccluded bool                `json:"losOccluded"`
	SubtleRing  bool                `json:"subtleRing"`
	SpawnMs     int64               `json:"spawnMs"`
	CloseMs     *int64              `json:"closeMs"`
	SpawnPos    []float64           `json:"spawnPos"`
	SpawnYaw    *float64            `json:"spawnYaw"`
	Tracks      []AbilityTrackPoint `json:"tracks"`
	WallPoints  []AbilityTrackPoint `json:"wallPoints"`
	Meta        map[string]any      `json:"meta,omitempty"`
}

// GroundVolumeSnapshot mirrors GroundVolumeSnapshot in src/types/replay.ts.
// Each polygon is a list of [x, y] world points.
type GroundVolumeSnapshot struct {
	T        int64         `json:"t"`
	Polygons [][][]float64 `json:"polygons"`
}

// GroundVolumeInstance mirrors GroundVolumeInstance in src/types/replay.ts.
type GroundVolumeInstance struct {
	ID          string                 `json:"id"`
	Round       int                    `json:"round"`
	Slot        *int                   `json:"slot"`
	Team        *string                `json:"team"`
	ClassPath   string                 `json:"classPath"`
	Name        string                 `json:"name"`
	Category    string                 `json:"category"`
	Color       string                 `json:"color"`
	AbilitySlot *string                `json:"abilitySlot"`
	IconPath    *string                `json:"iconPath"`
	SpawnMs     int64                  `json:"spawnMs"`
	CloseMs     *int64                 `json:"closeMs"`
	Snapshots   []GroundVolumeSnapshot `json:"snapshots"`
}

// StatusEffect kinds, as StatusEffectInterval.kind in src/types/replay.ts.
const (
	EffectBlind     = "blind"
	EffectNearsight = "nearsight"
	EffectConcuss   = "concuss"
	EffectSuppress  = "suppress"
	EffectDetain    = "detain"
	EffectSlow      = "slow"
	EffectRevealed  = "revealed"
	EffectTethered  = "tethered"
	EffectFragile   = "fragile"
	EffectOther     = "other"
)

// StatusEffectInterval mirrors StatusEffectInterval in src/types/replay.ts.
type StatusEffectInterval struct {
	Slot    int    `json:"slot"`
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
}

// Spike carrier kinds, as SpikeCarrierPoint.kind in src/types/replay.ts.
const (
	SpikeCarrierPlayer  = "player"
	SpikeCarrierLoose   = "loose"
	SpikeCarrierPlanted = "planted"
	SpikeCarrierProxy   = "proxy"
	SpikeCarrierUnknown = "unknown"
)

// SpikeCarrierPoint mirrors SpikeCarrierPoint in src/types/replay.ts.
type SpikeCarrierPoint struct {
	T      int64     `json:"t"`
	Kind   string    `json:"kind"`
	Slot   *int      `json:"slot"`
	InHand bool      `json:"inHand"`
	Pos    []float64 `json:"pos"`
}

// SpikeProgressPoint mirrors SpikeProgressPoint in src/types/replay.ts.
type SpikeProgressPoint struct {
	T        int64   `json:"t"`
	Kind     string  `json:"kind"`
	Slot     *int    `json:"slot"`
	Progress float64 `json:"progress"`
}

// SpikePlantedEvent mirrors SpikePlantedEvent in src/types/replay.ts.
type SpikePlantedEvent struct {
	Round       int       `json:"round"`
	T           int64     `json:"t"`
	Site        *string   `json:"site"`
	Pos         []float64 `json:"pos"`
	PlanterSlot *int      `json:"planterSlot"`
	DefuseMs    *int64    `json:"defuseMs"`
	DefuserSlot *int      `json:"defuserSlot"`
	ExplodeMs   *int64    `json:"explodeMs"`
}

// SpikeTimeline is ReplayBundle.spike in src/types/replay.ts.
type SpikeTimeline struct {
	CarrierTimeline  []SpikeCarrierPoint  `json:"carrierTimeline"`
	ProgressTimeline []SpikeProgressPoint `json:"progressTimeline"`
	PlantedEvents    []SpikePlantedEvent  `json:"plantedEvents"`
}

// Door kinds, as DoorKind in src/types/replay.ts.
const (
	DoorKindShutter   = "shutter"
	DoorKindRotating  = "rotating"
	DoorKindBreakable = "breakable"
)

// Door state kinds, as DoorStateKind in src/types/replay.ts.
const (
	DoorStateOpen      = "open"
	DoorStateOpening   = "opening"
	DoorStateClosing   = "closing"
	DoorStateClosed    = "closed"
	DoorStateRotating  = "rotating"
	DoorStateDestroyed = "destroyed"
)

// DoorSwitchDef mirrors DoorSwitchDef in src/types/replay.ts.
type DoorSwitchDef struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	Pos   []float64 `json:"pos"`
}

// DoorStateEvent mirrors DoorStateEvent in src/types/replay.ts. Hp, DurationMs,
// ActorSlot, ActorTeam and SwitchID are optional: stateAtTime distinguishes an
// absent actor from an actor-less reset, so they are pointers. A JSON null and
// an absent key both decode to nil here; the producers omit the keys rather
// than writing null, so the two cases do not arise in practice.
type DoorStateEvent struct {
	T          int64    `json:"t"`
	State      string   `json:"state"`
	Hp         *float64 `json:"hp,omitempty"`
	DurationMs *int64   `json:"durationMs,omitempty"`
	ActorSlot  *int     `json:"actorSlot,omitempty"`
	ActorTeam  *string  `json:"actorTeam,omitempty"`
	SwitchID   *string  `json:"switchId,omitempty"`
}

// DoorPressEvent mirrors DoorSwitchPressEvent in src/types/replay.ts.
type DoorPressEvent struct {
	T           int64     `json:"t"`
	Round       int       `json:"round"`
	SwitchID    string    `json:"switchId"`
	SwitchLabel string    `json:"switchLabel"`
	Pos         []float64 `json:"pos"`
	Slot        *int      `json:"slot"`
	Team        *string   `json:"team"`
	Action      string    `json:"action"`
	DurationMs  int64     `json:"durationMs"`
}

// MapDoor mirrors MapDoorInstance in src/types/replay.ts.
type MapDoor struct {
	ID           string           `json:"id"`
	Kind         string           `json:"kind"`
	Name         string           `json:"name"`
	P1           []float64        `json:"p1"`
	P2           []float64        `json:"p2"`
	InitialState string           `json:"initialState"`
	MaxHp        *float64         `json:"maxHp"`
	Switches     []DoorSwitchDef  `json:"switches"`
	Events       []DoorStateEvent `json:"events"`
	Presses      []DoorPressEvent `json:"presses"`
}
