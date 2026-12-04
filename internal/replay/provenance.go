package replay

import (
	"fmt"
	"strings"

	"github.com/sitne/vlreplay/internal/library"
)

// ProvenanceKind classifies the actual underlying engine/pipeline that produced
// a replay, even though the viewer renders all of them through the same UI.
type ProvenanceKind string

const (
	ProvenanceVRF    ProvenanceKind = "vrf"
	ProvenanceRIBVOD ProvenanceKind = "rib+vod"
	ProvenanceVLRVOD ProvenanceKind = "vlr+vod"
	ProvenanceRIB    ProvenanceKind = "rib"
	ProvenanceVOD    ProvenanceKind = "vod"
	ProvenanceImport ProvenanceKind = "imported"
)

// SourceProvenance describes where a replay came from and what data fidelity is
// available, so the UI can keep one unified viewer while transparently
// explaining what is running under the hood.
type SourceProvenance struct {
	Kind             ProvenanceKind `json:"kind"`
	RawSourceTag     string         `json:"rawSourceTag,omitempty"`
	BadgeLabel       string         `json:"badgeLabel"`
	BadgeColorHex    string         `json:"badgeColorHex"`
	SummaryJP        string         `json:"summaryJp"`
	ContinuousPos    bool           `json:"continuousPos"`
	ApproxSampleHz   float64        `json:"approxSampleHz,omitempty"`
	HasFacing        bool           `json:"hasFacing"`
	HasAbilityCoords bool           `json:"hasAbilityCoords"`
	HasEventAnchors  bool           `json:"hasEventAnchors"`
	HasHUDState      bool           `json:"hasHudState"`
}

// TooltipJP returns a concise multi-clause Japanese explanation for the top-bar
// source badge tooltip and inspector panels.
func (p SourceProvenance) TooltipJP() string {
	if p.SummaryJP == "" {
		return ""
	}
	var caps []string
	if p.ContinuousPos {
		if p.ApproxSampleHz >= 1 {
			caps = append(caps, fmt.Sprintf("連続座標 (約%.0fHz)", p.ApproxSampleHz))
		} else {
			caps = append(caps, "連続座標")
		}
	} else {
		caps = append(caps, "イベント時点の座標のみ")
	}
	if p.HasFacing {
		caps = append(caps, "視線あり")
	}
	if p.HasEventAnchors {
		caps = append(caps, "公式イベントアンカー")
	}
	if p.HasAbilityCoords {
		caps = append(caps, "スキル位置あり")
	} else {
		caps = append(caps, "スキル位置なし")
	}
	return p.SummaryJP + "（" + strings.Join(caps, " / ") + "）"
}

// inferProvenance derives SourceProvenance from the library source, optional
// replayData.source tag (e.g. "riot", "rib+vod", "vod"), and observed bundle
// signal density (snapshot cadence, abilities, HP timeline).
func inferProvenance(b *Bundle, rawTag string) SourceProvenance {
	tag := strings.ToLower(strings.TrimSpace(rawTag))
	hasAbilities := len(b.Abilities) > 0 || len(b.GroundVolumes) > 0
	hasHUD := len(b.HpTimeline) > 0 || len(b.WeaponTimeline) > 0 || len(b.EconomyTimeline) > 0

	if b.Source == library.SourceVLRR {
		return SourceProvenance{
			Kind:             ProvenanceVRF,
			RawSourceTag:     tag,
			BadgeLabel:       "VRF",
			BadgeColorHex:    "#7dd3fc",
			SummaryJP:        ".vrf リプレイバンドル",
			ContinuousPos:    true,
			ApproxSampleHz:   60,
			HasFacing:        true,
			HasAbilityCoords: true,
			HasEventAnchors:  true,
			HasHUDState:      true,
		}
	}

	// Estimate snapshot sampling cadence across v2t poseTracks to distinguish
	// continuous VOD tracking (~2-10 Hz) from sparse Riot/RIB event snapshots.
	hz, hasFacing := estimateTrackCadence(b.poseTracks)
	continuous := hz >= 1.0

	switch {
	case tag == "rib+vod" || tag == "rib_vod":
		return SourceProvenance{
			Kind:             ProvenanceRIBVOD,
			RawSourceTag:     tag,
			BadgeLabel:       "RIB+VOD",
			BadgeColorHex:    "#6ee7b7",
			SummaryJP:        "RIB.GG アンカー＋VOD ミニマップ解析",
			ContinuousPos:    true,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  true,
			HasHUDState:      hasHUD,
		}
	case tag == "vlr+vod" || tag == "vlr_vod":
		return SourceProvenance{
			Kind:             ProvenanceVLRVOD,
			RawSourceTag:     tag,
			BadgeLabel:       "VLR+VOD",
			BadgeColorHex:    "#c4b5fd",
			SummaryJP:        "VLR.gg 試合情報＋VOD ミニマップ解析",
			ContinuousPos:    true,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  true,
			HasHUDState:      hasHUD,
		}
	case tag == "riot" || tag == "rib":
		if continuous {
			return SourceProvenance{
				Kind:             ProvenanceRIBVOD,
				RawSourceTag:     tag,
				BadgeLabel:       "RIB+VOD",
				BadgeColorHex:    "#6ee7b7",
				SummaryJP:        "RIB.GG データ＋連続位置リプレイ",
				ContinuousPos:    true,
				ApproxSampleHz:   hz,
				HasFacing:        hasFacing,
				HasAbilityCoords: hasAbilities,
				HasEventAnchors:  true,
				HasHUDState:      hasHUD,
			}
		}
		return SourceProvenance{
			Kind:             ProvenanceRIB,
			RawSourceTag:     tag,
			BadgeLabel:       "RIB",
			BadgeColorHex:    "#f9a8d4",
			SummaryJP:        "RIB.GG イベントスナップショット",
			ContinuousPos:    false,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  true,
			HasHUDState:      hasHUD,
		}
	case tag == "vod" || tag == "vod-cv":
		return SourceProvenance{
			Kind:             ProvenanceVOD,
			RawSourceTag:     tag,
			BadgeLabel:       "VOD",
			BadgeColorHex:    "#c4b5fd",
			SummaryJP:        "動画単体解析（HUD連動＋ミニマップPose）",
			ContinuousPos:    continuous,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  false,
			HasHUDState:      hasHUD,
		}
	case b.Source == library.SourceV2T:
		return SourceProvenance{
			Kind:             ProvenanceVLRVOD,
			RawSourceTag:     tag,
			BadgeLabel:       "VOD",
			BadgeColorHex:    "#c4b5fd",
			SummaryJP:        "VLR.gg の試合情報と VOD から抽出したリプレイ",
			ContinuousPos:    continuous,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  len(b.Kills) > 0,
			HasHUDState:      hasHUD,
		}
	default:
		return SourceProvenance{
			Kind:             ProvenanceImport,
			RawSourceTag:     tag,
			BadgeLabel:       "インポート",
			BadgeColorHex:    "#fcd34d",
			SummaryJP:        "手動で取り込んだ JSON リプレイ",
			ContinuousPos:    continuous,
			ApproxSampleHz:   hz,
			HasFacing:        hasFacing,
			HasAbilityCoords: hasAbilities,
			HasEventAnchors:  len(b.Kills) > 0,
			HasHUDState:      hasHUD,
		}
	}
}

func estimateTrackCadence(tracks []roundPoseTracks) (float64, bool) {
	var totalSamples int
	var totalSpanSec float64
	hasFacing := false
	for _, rt := range tracks {
		for _, samples := range rt.slots {
			if len(samples) < 2 {
				continue
			}
			spanMs := samples[len(samples)-1].t - samples[0].t
			if spanMs > 0 {
				totalSamples += len(samples) - 1
				totalSpanSec += float64(spanMs) / 1000.0
			}
			if !hasFacing {
				for _, s := range samples {
					if s.yaw != 0 {
						hasFacing = true
						break
					}
				}
			}
		}
	}
	if totalSpanSec <= 0 {
		return 0, hasFacing
	}
	return float64(totalSamples) / totalSpanSec, hasFacing
}
