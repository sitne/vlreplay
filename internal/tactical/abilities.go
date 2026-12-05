package tactical

import (
	"strings"

	"github.com/sitne/vlreplay/internal/replay"
)

// Tactical shapes for strat board utility/ability tokens.
const (
	ShapePoint  = "point"  // single-click point icon (flash, dart origin, camera, spike)
	ShapeCircle = "circle" // single-click real-scale radius circle (smoke, molly, scan zone)
	ShapeWall   = "wall"   // 2-point drag tactical line/barrier (Viper wall, Harbor wall, Sage wall, Astra wall)
	ShapeCone   = "cone"   // 2-point drag directional cone/corridor (flash direction, paranoia, recon direction)
)

// AbilitySpec describes the tactical geometry and visual defaults for one
// VALORANT agent ability when placed on a Strat Board.
type AbilitySpec struct {
	Kind        string  // TokenSmoke | TokenMolly | TokenWall | TokenFlash | TokenAbility
	Shape       string  // ShapePoint | ShapeCircle | ShapeWall | ShapeCone
	RadiusCm    float64 // world-cm radius for ShapeCircle (0 for non-circle)
	Color       string  // War Room hex accent
	ShortBadge  string  // compact 1-2 char Japanese badge (煙 / 壁 / 帯 / 閃 / 索)
	LOSOccluded bool
}

// ResolveAbilitySpec returns realistic tactical geometry (smoke radius, wall
// vs circle vs cone shape, and colour) for an agent ability by agent name,
// ability slot, and ability display name. Unknown abilities fall back cleanly
// to a compact point ability badge.
func ResolveAbilitySpec(agentName, slot, abilityName string) AbilitySpec {
	ag := strings.ToLower(strings.TrimSpace(agentName))
	sl := strings.ToLower(strings.TrimSpace(slot))
	ab := strings.ToLower(strings.TrimSpace(abilityName))

	// Exact / keyword matches across VALORANT roster.
	switch {
	// --- Walls (2-point drag) ---
	case containsAny(ab, "toxic screen", "トキシックスクリーン") || (ag == "viper" && sl == "ability2"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#22c55e", ShortBadge: "壁"}
	case containsAny(ab, "high tide", "ハイタイド") || (ag == "harbor" && sl == "ability2"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#06b6d4", ShortBadge: "壁"}
	case containsAny(ab, "cascade", "カスケード") || (ag == "harbor" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#22d3ee", ShortBadge: "壁"}
	case containsAny(ab, "barrier orb", "バリアオーブ") || (ag == "sage" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#38bdf8", ShortBadge: "壁"}
	case containsAny(ab, "cosmic divide", "コズミックディバイド") || (ag == "astra" && sl == "ultimate"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#a855f7", ShortBadge: "壁"}
	case containsAny(ab, "fast lane", "ファストレーン") || (ag == "neon" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#38bdf8", ShortBadge: "壁"}
	case ab == "blaze" || strings.Contains(ab, "ブレイズ") || (ag == "phoenix" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#f97316", ShortBadge: "壁"}
	case containsAny(ab, "shear", "シアー") || (ag == "vyse" && sl == "ability1"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#a78bfa", ShortBadge: "壁"}
	case containsAny(ab, "fault line", "フォールトライン", "rolling thunder", "ローリングサンダー"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#fb923c", ShortBadge: "波"}
	case containsAny(ab, "paranoia", "パラノイア") || (ag == "omen" && sl == "ability1"):
		return AbilitySpec{Kind: TokenCone, Shape: ShapeCone, Color: "#818cf8", ShortBadge: "閃"}
	case containsAny(ab, "contingency", "コンティンジェンシー") || (ag == "iso" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#818cf8", ShortBadge: "壁"}
	case containsAny(ab, "trapwire", "トラップワイヤー") || (ag == "cypher" && sl == "grenade"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#94a3b8", ShortBadge: "罠"}

	}

	if rule, ok := replay.LookupAbilityByName(abilityName); ok && rule.RadiusCm >= 250 &&
		(rule.Shape == "circle" || rule.Shape == "pulse" || rule.Shape == "") {
		kind := TokenAbility
		badge := "技"
		switch rule.Category {
		case "smoke":
			kind, badge = TokenSmoke, "煙"
		case "molly", "slow", "ult":
			kind, badge = TokenMolly, "帯"
		case "recon":
			kind, badge = TokenAbility, "索"
		case "trap":
			kind, badge = TokenAbility, "罠"
		case "flash":
			kind, badge = TokenFlash, "閃"
		}
		col := rule.Color
		if col == "" {
			col = DefaultTokenColor(kind, "")
		}
		return AbilitySpec{
			Kind:        kind,
			Shape:       ShapeCircle,
			RadiusCm:    rule.RadiusCm,
			Color:       col,
			ShortBadge:  badge,
			LOSOccluded: rule.LOSOccluded,
		}
	}

	switch {
	// --- Smokes (real-scale circles) ---
	case containsAny(ab, "sky smoke", "スカイスモーク") || (ag == "brimstone" && sl == "ability2"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 415, Color: "#fb923c", ShortBadge: "煙"}
	case containsAny(ab, "dark cover", "ダークカヴァー") || (ag == "omen" && sl == "ability2"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 410, Color: "#818cf8", ShortBadge: "煙"}
	case containsAny(ab, "nebula", "ネビュラ") || (ag == "astra" && sl == "ability2"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 415, Color: "#a855f7", ShortBadge: "煙"}
	case containsAny(ab, "poison cloud", "ポイズンクラウド") || (ag == "viper" && sl == "ability1"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 450, Color: "#22c55e", ShortBadge: "煙"}
	case containsAny(ab, "ruse", "ルーズ") || (ag == "clove" && sl == "ability2"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 410, Color: "#e879f9", ShortBadge: "煙"}
	case containsAny(ab, "cove", "コーヴ") || (ag == "harbor" && sl == "ability1"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 460, Color: "#06b6d4", ShortBadge: "煙"}
	case containsAny(ab, "cloudburst", "クラウドバースト") || (ag == "jett" && sl == "grenade"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 275, Color: "#7dd3fc", ShortBadge: "煙"}
	case containsAny(ab, "cyber cage", "サイバーケージ") || (ag == "cypher" && sl == "ability1"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 400, Color: "#94a3b8", ShortBadge: "煙"}

	// --- Mollies / Area Zones (real-scale circles) ---
	case containsAny(ab, "incendiary", "インセンディアリー", "snake bite", "スネークバイト", "nanoswarm", "ナノスワーム",
		"hot hands", "ホットハンズ", "frag/ment", "フラグ/メント", "mosh pit", "モッシュピット", "guided salvo", "ガイデッドサルヴォ"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 420, Color: "#f97316", ShortBadge: "帯"}
	case containsAny(ab, "slow orb", "スロウオーブ"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 650, Color: "#38bdf8", ShortBadge: "帯"}
	case containsAny(ab, "gravity well", "グラビティウェル", "nova pulse", "ノヴァパルス"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 475, Color: "#a855f7", ShortBadge: "帯"}
	case containsAny(ab, "seize", "シーズ", "meddle", "メドル", "gravnet", "グラヴネット",
		"saturate", "サチュレート", "razorvine", "レーザーヴァイン", "special delivery", "スペシャルデリバリー"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 420, Color: "#c084fc", ShortBadge: "帯"}
	case containsAny(ab, "armageddon", "アルマゲドン", "convergent paths", "コンバージェントパス"):
		return AbilitySpec{Kind: TokenWall, Shape: ShapeWall, Color: "#f97316", ShortBadge: "波"}
	case containsAny(ab, "steel garden", "スチールガーデン"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 3250, Color: "#a78bfa", ShortBadge: "帯"}
	case containsAny(ab, "lockdown", "ロックダウン"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 3250, Color: "#facc15", ShortBadge: "帯"}
	case containsAny(ab, "orbital strike", "オービタルストライク"):
		return AbilitySpec{Kind: TokenMolly, Shape: ShapeCircle, RadiusCm: 850, Color: "#f97316", ShortBadge: "帯"}
	case containsAny(ab, "viper's pit", "ヴァイパーズピット"):
		return AbilitySpec{Kind: TokenSmoke, Shape: ShapeCircle, RadiusCm: 1000, Color: "#22c55e", ShortBadge: "煙"}

	// --- Recon / Scan Zones ---
	case containsAny(ab, "recon bolt", "リコンボルト"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCircle, RadiusCm: 2900, Color: "#38bdf8", ShortBadge: "索", LOSOccluded: true}
	case containsAny(ab, "haunt", "ホウント"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCircle, RadiusCm: 2500, Color: "#38bdf8", ShortBadge: "索", LOSOccluded: true}
	case containsAny(ab, "zero/point", "ゼロ/ポイント"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCircle, RadiusCm: 1500, Color: "#38bdf8", ShortBadge: "索"}
	case containsAny(ab, "trademark", "トレードマーク"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCircle, RadiusCm: 1000, Color: "#facc15", ShortBadge: "罠"}
	case containsAny(ab, "alarmbot", "アラームボット"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCircle, RadiusCm: 550, Color: "#facc15", ShortBadge: "罠"}

	// --- Flashes / Directional Cones ---
	case containsAny(ab, "flash", "フラッシュ", "curveball", "カーブボール", "guiding light", "ガイディングライト",
		"blindside", "ブラインドサイド", "leer", "リーア", "dizzy", "ディジー", "arc rose", "アークローズ"):
		return AbilitySpec{Kind: TokenFlash, Shape: ShapeCone, Color: "#fde047", ShortBadge: "閃"}
	case containsAny(ab, "drone", "ドローン", "prowler", "プラウラー", "trailblazer", "トレイルブレイザー",
		"wingman", "ウィングマン", "boom bot", "ブームボット", "stealth", "spycam", "スパイカメラ", "turret", "タレット"):
		return AbilitySpec{Kind: TokenAbility, Shape: ShapeCone, Color: "#6be29b", ShortBadge: "索"}
	}

	// Default ability badge (point).
	return AbilitySpec{
		Kind:       TokenAbility,
		Shape:      ShapePoint,
		Color:      "#a78bfa",
		ShortBadge: "技",
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
