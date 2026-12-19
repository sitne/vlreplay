package spec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	DefaultSourceURL = "https://valorant.gs/api/v1/"
	DefaultBuild     = "13.11.00.6022148"
)

var (
	ErrInvalidSnapshot  = errors.New("spec: invalid snapshot")
	ErrInvalidTransform = errors.New("spec: invalid transform")
)

type Store interface {
	LoadSnapshot(ctx context.Context) (*Snapshot, error)
}

type Meta struct {
	SchemaVersion string
	Build         string
	Source        string
	FetchedAt     time.Time
}

type Snapshot struct {
	meta         Meta
	maps         []MapSpec
	mapsBySlug   map[string]int
	agents       []AgentSpec
	agentsBySlug map[string]int
	spike        SpikeRules
	game         GameSpec
}

func NewSnapshot(meta Meta, maps []MapSpec, agents []AgentSpec, spike SpikeRules, game GameSpec) (*Snapshot, error) {
	if strings.TrimSpace(meta.Build) == "" {
		return nil, fmt.Errorf("%w: meta.build is required", ErrInvalidSnapshot)
	}
	if strings.TrimSpace(meta.Source) == "" {
		meta.Source = DefaultSourceURL
	}

	clonedMaps := make([]MapSpec, len(maps))
	mapsBySlug := make(map[string]int, len(maps))
	for i, m := range maps {
		slug := normalizeSlug(m.Slug)
		if slug == "" {
			return nil, fmt.Errorf("%w: map at index %d has empty slug", ErrInvalidSnapshot, i)
		}
		if _, exists := mapsBySlug[slug]; exists {
			return nil, fmt.Errorf("%w: duplicate map slug %q", ErrInvalidSnapshot, slug)
		}
		if !m.Transform.IsValid() {
			return nil, fmt.Errorf("%w: map %q: %w", ErrInvalidSnapshot, slug, ErrInvalidTransform)
		}
		m.Slug = slug
		m.callouts = slices.Clone(m.callouts)
		m.markers = slices.Clone(m.markers)
		clonedMaps[i] = m
		mapsBySlug[slug] = i
	}

	clonedAgents := make([]AgentSpec, len(agents))
	agentsBySlug := make(map[string]int, len(agents))
	for i, a := range agents {
		slug := normalizeSlug(a.Slug)
		if slug == "" {
			return nil, fmt.Errorf("%w: agent at index %d has empty slug", ErrInvalidSnapshot, i)
		}
		if _, exists := agentsBySlug[slug]; exists {
			return nil, fmt.Errorf("%w: duplicate agent slug %q", ErrInvalidSnapshot, slug)
		}
		a.Slug = slug
		a.abilities = slices.Clone(a.abilities)
		clonedAgents[i] = a
		agentsBySlug[slug] = i
	}

	return &Snapshot{
		meta:         meta,
		maps:         clonedMaps,
		mapsBySlug:   mapsBySlug,
		agents:       clonedAgents,
		agentsBySlug: agentsBySlug,
		spike:        spike,
		game:         game,
	}, nil
}

func (s *Snapshot) Meta() Meta {
	if s == nil {
		return Meta{}
	}
	return s.meta
}

func (s *Snapshot) Build() string {
	if s == nil {
		return ""
	}
	return s.meta.Build
}

func (s *Snapshot) Source() string {
	if s == nil {
		return ""
	}
	return s.meta.Source
}

func (s *Snapshot) Maps() []MapSpec {
	if s == nil || len(s.maps) == 0 {
		return nil
	}
	out := make([]MapSpec, len(s.maps))
	for i, m := range s.maps {
		out[i] = m.clone()
	}
	return out
}

func (s *Snapshot) Agents() []AgentSpec {
	if s == nil || len(s.agents) == 0 {
		return nil
	}
	out := make([]AgentSpec, len(s.agents))
	for i, a := range s.agents {
		out[i] = a.clone()
	}
	return out
}

func (s *Snapshot) Spike() SpikeRules {
	if s == nil {
		return SpikeRules{}
	}
	return s.spike
}

func (s *Snapshot) Game() GameSpec {
	if s == nil {
		return GameSpec{}
	}
	return s.game
}

func (s *Snapshot) MapBySlug(slug string) (MapSpec, bool) {
	if s == nil {
		return MapSpec{}, false
	}
	idx, ok := s.mapsBySlug[normalizeSlug(slug)]
	if !ok {
		return MapSpec{}, false
	}
	return s.maps[idx].clone(), true
}

func (s *Snapshot) AgentBySlug(slug string) (AgentSpec, bool) {
	if s == nil {
		return AgentSpec{}, false
	}
	idx, ok := s.agentsBySlug[normalizeSlug(slug)]
	if !ok {
		return AgentSpec{}, false
	}
	return s.agents[idx].clone(), true
}

type TeleporterLink struct {
	LinkID string
	From   Marker
	To     Marker
	OneWay bool
}

func (s *Snapshot) TeleporterLinks(mapSlug string) []TeleporterLink {
	m, ok := s.MapBySlug(mapSlug)
	if !ok || len(m.markers) == 0 {
		return nil
	}

	byID := make(map[string]Marker)
	var teleporters []Marker
	for _, mk := range m.markers {
		if !isTeleporterKind(mk.Kind) {
			continue
		}
		teleporters = append(teleporters, mk)
		if mk.ID != "" {
			byID[mk.ID] = mk
		}
	}
	if len(teleporters) == 0 {
		return nil
	}

	var links []TeleporterLink
	seenPairs := make(map[string]bool)

	for _, src := range teleporters {
		if src.TargetID == "" {
			continue
		}
		dst, ok := byID[src.TargetID]
		if !ok {
			continue
		}
		pairKey := src.ID + "->" + dst.ID
		if seenPairs[pairKey] {
			continue
		}
		seenPairs[pairKey] = true
		linkID := src.LinkID
		if linkID == "" {
			linkID = dst.LinkID
		}
		links = append(links, TeleporterLink{
			LinkID: linkID,
			From:   src,
			To:     dst,
			OneWay: src.OneWay,
		})
	}

	grouped := make(map[string][]Marker)
	var groupOrder []string
	for _, tp := range teleporters {
		if tp.LinkID == "" || tp.TargetID != "" {
			continue
		}
		if _, exists := grouped[tp.LinkID]; !exists {
			groupOrder = append(groupOrder, tp.LinkID)
		}
		grouped[tp.LinkID] = append(grouped[tp.LinkID], tp)
	}
	for _, linkID := range groupOrder {
		group := grouped[linkID]
		if len(group) < 2 {
			continue
		}
		for i := 0; i+1 < len(group); i += 2 {
			a, b := group[i], group[i+1]
			keyAB := a.ID + "->" + b.ID
			if !seenPairs[keyAB] {
				seenPairs[keyAB] = true
				links = append(links, TeleporterLink{
					LinkID: linkID,
					From:   a,
					To:     b,
					OneWay: a.OneWay,
				})
			}
			if !a.OneWay && !b.OneWay {
				keyBA := b.ID + "->" + a.ID
				if !seenPairs[keyBA] {
					seenPairs[keyBA] = true
					links = append(links, TeleporterLink{
						LinkID: linkID,
						From:   b,
						To:     a,
						OneWay: false,
					})
				}
			}
		}
	}

	return links
}

type MapSpec struct {
	Slug        string
	DisplayName string
	UUID        string
	AssetPath   string
	Coordinates string
	MinimapPath string
	Transform   Transform
	callouts    []Callout
	markers     []Marker
}

func (m MapSpec) Callouts() []Callout { return slices.Clone(m.callouts) }
func (m MapSpec) Markers() []Marker   { return slices.Clone(m.markers) }

func (m MapSpec) clone() MapSpec {
	m.callouts = slices.Clone(m.callouts)
	m.markers = slices.Clone(m.markers)
	return m
}

type Transform struct {
	XMultiplier float64 `json:"x_multiplier"`
	YMultiplier float64 `json:"y_multiplier"`
	XAdd        float64 `json:"x_add"`
	YAdd        float64 `json:"y_add"`
}

func (t Transform) IsValid() bool {
	return t.XMultiplier != 0 &&
		t.YMultiplier != 0 &&
		isFinite(t.XMultiplier) &&
		isFinite(t.YMultiplier) &&
		isFinite(t.XAdd) &&
		isFinite(t.YAdd)
}

func (t Transform) WorldToUV(x, y float64) (u, v float64) {
	u = y*t.XMultiplier + t.XAdd
	v = x*t.YMultiplier + t.YAdd
	return u, v
}

func (t Transform) UVToWorld(u, v float64) (x, y float64) {
	if t.XMultiplier == 0 || t.YMultiplier == 0 {
		return math.NaN(), math.NaN()
	}
	y = (u - t.XAdd) / t.XMultiplier
	x = (v - t.YAdd) / t.YMultiplier
	return x, y
}

type Callout struct {
	RegionName      string
	SuperRegionName string
	Location        [3]float64
	HasBox          bool
	Box             CalloutBox
}

type CalloutBox struct {
	Min [3]float64 `json:"min"`
	Max [3]float64 `json:"max"`
}

type Marker struct {
	ID       string
	Kind     string
	Label    string
	Site     string
	LinkID   string
	TargetID string
	OneWay   bool
	Position [3]float64
	Radius   float64
}

type AgentSpec struct {
	Slug        string
	DisplayName string
	UUID        string
	Role        string
	Description string
	IconPath    string
	abilities   []AbilitySpec
}

func (a AgentSpec) Abilities() []AbilitySpec { return slices.Clone(a.abilities) }

func (a AgentSpec) clone() AgentSpec {
	a.abilities = slices.Clone(a.abilities)
	return a
}

type AbilitySpec struct {
	Slot        string  `json:"slot"`
	DisplayName string  `json:"display_name"`
	Description string  `json:"description"`
	IconPath    string  `json:"icon_path"`
	Cost        int     `json:"cost"`
	MaxCharges  int     `json:"max_charges"`
	CooldownSec float64 `json:"cooldown_sec"`
}

type SpikeRules struct {
	PlantTimeSec    float64 `json:"plant_time_sec"`
	DefuseTimeSec   float64 `json:"defuse_time_sec"`
	DefuseHalfSec   float64 `json:"defuse_half_sec"`
	DetonateTimeSec float64 `json:"detonate_time_sec"`
	BlastRadius     float64 `json:"blast_radius"`
	KillRadius      float64 `json:"kill_radius"`
}

type GameSpec struct {
	RoundTimeSec     float64 `json:"round_time_sec"`
	BuyTimeSec       float64 `json:"buy_time_sec"`
	PostRoundTimeSec float64 `json:"post_round_time_sec"`
	RegulationRounds int     `json:"regulation_rounds"`
	MaxRounds        int     `json:"max_rounds"`
	OvertimeRoundCap int     `json:"overtime_round_cap"`
}

func normalizeSlug(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
func isTeleporterKind(kind string) bool {
	return strings.EqualFold(strings.TrimSpace(kind), "teleporter")
}
func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
