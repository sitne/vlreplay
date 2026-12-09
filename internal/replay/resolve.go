package replay

import (
	_ "embed"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/sitne/vlreplay/internal/assets"
)

var (
	// slugNoiseRe collapses every run of non-alphanumerics, as
	// normalizeSlug's /[^a-z0-9]+/g does.
	slugNoiseRe = regexp.MustCompile(`[^a-z0-9]+`)
	// titleSeparatorsRe replaces underscores and hyphens with spaces, as
	// titleCase's /[_-]+/g does.
	titleSeparatorsRe = regexp.MustCompile(`[_-]+`)
	// nonAlnumRe strips everything that is not a lowercase letter or digit.
	nonAlnumRe = regexp.MustCompile(`[^a-z0-9]`)
)

// normalizeSlug copies normalizeSlug in src/lib/v2tAdapter.ts: trim, lowercase,
// drop apostrophes, collapse the rest to single hyphens and trim them.
func normalizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.NewReplacer("'", "", "\u2019", "").Replace(s)
	s = slugNoiseRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// titleCase copies titleCase in src/lib/v2tAdapter.ts: split on runs of
// underscores, hyphens or whitespace and uppercase each part's first letter,
// leaving the rest as written. "corrode_v2" becomes "Corrode V2", which is the
// map level name the fallback map URL needs.
func titleCase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = titleSeparatorsRe.ReplaceAllString(raw, " ")
	parts := strings.Fields(raw)
	for i, part := range parts {
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

// compactAlnum strips everything but lowercase letters and digits, as
// .replace(/[^a-z0-9]/g, ”) does.
func compactAlnum(lower string) string {
	return nonAlnumRe.ReplaceAllString(lower, "")
}

// resolveMapAsset copies resolveMapAsset in src/lib/coords.ts: an exact
// mapsByUrl key first, then a case-insensitive display-name or map-URL-suffix
// match, so the v2t slug "lotus" resolves to /Game/Maps/Jam/Jam.
func resolveMapAsset(mapKey string, meta *assets.Metadata) *assets.MapAsset {
	if meta == nil || mapKey == "" {
		return nil
	}
	if m, ok := meta.MapsByUrl[mapKey]; ok {
		return &m
	}
	norm := strings.ToLower(strings.TrimSpace(mapKey))
	var best *assets.MapAsset
	bestScore := -1
	for _, url := range sortedKeys(meta.MapsByUrl) {
		m := meta.MapsByUrl[url]
		lowerURL := strings.ToLower(m.MapURL)
		if strings.ToLower(m.DisplayName) != norm &&
			!strings.HasSuffix(lowerURL, "/"+norm) &&
			lowerURL != norm {
			continue
		}
		score := 0
		if m.XMultiplier != 0 && m.YMultiplier != 0 {
			score += 2
		}
		if m.DisplayIconPath != nil && strings.HasPrefix(*m.DisplayIconPath, "/assets/") {
			score++
		}
		if score > bestScore {
			copyM := m
			best = &copyM
			bestScore = score
		}
	}
	return best
}

// ResolveMapAsset resolves a map key (a VOD slug, display name or mapsByUrl
// key) to its asset entry, with the same rules resolveMapAsset applies when
// the loaders map a bundle's mapUrl; nil means the metadata has no such map.
func ResolveMapAsset(mapKey string, meta *assets.Metadata) *assets.MapAsset {
	return resolveMapAsset(mapKey, meta)
}

// ResolveAgentAsset resolves an agent slug, display name or developer name to
// its asset entry, with the same matching rules resolveAgentAsset applies to a
// v2t roster. It returns nil for an agent the metadata does not describe.
func ResolveAgentAsset(agentRaw string, meta *assets.Metadata) *assets.AgentAsset {
	return resolveAgentAsset(agentRaw, meta)
}

// resolveAgentAsset copies resolveAgentAsset in src/lib/v2tAdapter.ts: the
// developer-name and uuid maps first, then a scan over every agent comparing
// the display name, the developer name, their normalized slugs and their
// alphanumeric-only forms ("KAY/O" matches "kayo").
func resolveAgentAsset(agentRaw string, meta *assets.Metadata) *assets.AgentAsset {
	if meta == nil || agentRaw == "" {
		return nil
	}
	low := strings.ToLower(strings.TrimSpace(agentRaw))
	norm := normalizeSlug(agentRaw)
	compact := compactAlnum(low)

	if ag, ok := meta.AgentsByDev[low]; ok {
		return &ag
	}
	if ag, ok := meta.AgentsByUuid[low]; ok {
		return &ag
	}
	for _, uuid := range sortedKeys(meta.AgentsByUuid) {
		ag := meta.AgentsByUuid[uuid]
		displayName := strings.ToLower(ag.DisplayName)
		developerName := strings.ToLower(ag.DeveloperName)
		if displayName == low ||
			developerName == low ||
			normalizeSlug(ag.DisplayName) == norm ||
			compactAlnum(displayName) == compact {
			return &ag
		}
	}
	return nil
}

// abilityIcon is resolveAbilityIcon's result in src/lib/v2tAdapter.ts: the
// asset-backed display name plus the ability slot and icon the renderer shows.
type abilityIcon struct {
	displayName string
	slot        *string
	iconPath    *string
}

// resolveAbilityIcon copies resolveAbilityIcon in src/lib/v2tAdapter.ts. It
// matches by ability display name or catalog slot on the caster's agent first,
// then on every agent, and finally falls back to a title-cased slug. The
// agents' ability maps are iterated in sorted key order so the answer does not
// depend on Go's map iteration order.
func resolveAbilityIcon(abilitySlug string, caster *assets.AgentAsset, meta *assets.Metadata) abilityIcon {
	norm := normalizeSlug(abilitySlug)
	matchInAgent := func(ag *assets.AgentAsset) *assets.AbilityAsset {
		if ag == nil || len(ag.Abilities) == 0 {
			return nil
		}
		for _, slotKey := range sortedKeys(ag.Abilities) {
			ability := ag.Abilities[slotKey]
			if normalizeSlug(ability.DisplayName) == norm || normalizeSlug(slotKey) == norm {
				return &ability
			}
		}
		return nil
	}
	toIcon := func(ability *assets.AbilityAsset) abilityIcon {
		slot := ability.Slot
		return abilityIcon{
			displayName: ability.DisplayName,
			slot:        &slot,
			iconPath:    ability.IconPath,
		}
	}

	if hit := matchInAgent(caster); hit != nil {
		return toIcon(hit)
	}
	if meta != nil {
		for _, uuid := range sortedKeys(meta.AgentsByUuid) {
			ag := meta.AgentsByUuid[uuid]
			if hit := matchInAgent(&ag); hit != nil {
				return toIcon(hit)
			}
		}
		if norm == "smoke" {
			// The generic "smoke" utility a VOD producer emits has no agent
			// asset of its own; borrow the first smoke ability icon.
			for _, fallback := range []string{"dark-cover", "sky-smoke", "nebula"} {
				for _, uuid := range sortedKeys(meta.AgentsByUuid) {
					ag := meta.AgentsByUuid[uuid]
					for _, slotKey := range sortedKeys(ag.Abilities) {
						ability := ag.Abilities[slotKey]
						if normalizeSlug(ability.DisplayName) == fallback && ability.IconPath != nil {
							slot := ability.Slot
							return abilityIcon{displayName: "Smoke", slot: &slot, iconPath: ability.IconPath}
						}
					}
				}
			}
		}
	}
	return abilityIcon{displayName: titleCase(abilitySlug)}
}

// utilityClass is classifyUtility's result: the render category plus the
// default size and lifetime the frame state falls back to when the document
// does not say.
type utilityClass struct {
	category        string
	defaultRadiusCm float64
	defaultDurMs    int64
	losOccluded     bool
	subtleRing      bool
}

//go:embed abilities.json
var abilitiesCatalogJSON []byte

type abilityCatalogFile struct {
	Version int `json:"version"`
	Smokes  map[string]struct {
		RadiusCm float64 `json:"radiusCm"`
		DurMs    int64   `json:"durMs"`
	} `json:"smokes"`
	Walls   []string `json:"walls"`
	Traps   []string `json:"traps"`
	Recons  []string `json:"recons"`
	Flashes []string `json:"flashes"`
	Mollies []string `json:"mollies"`
}

var (
	smokeDefaults map[string]struct {
		radiusCm float64
		durMs    int64
	}
	wallSlugs  map[string]struct{}
	trapSlugs  map[string]struct{}
	reconSlugs map[string]struct{}
	flashSlugs map[string]struct{}
	mollySlugs map[string]struct{}
)

func init() {
	var cat abilityCatalogFile
	if err := json.Unmarshal(abilitiesCatalogJSON, &cat); err != nil {
		panic("decode embedded abilities.json: " + err.Error())
	}
	smokeDefaults = make(map[string]struct {
		radiusCm float64
		durMs    int64
	}, len(cat.Smokes))
	for k, v := range cat.Smokes {
		smokeDefaults[k] = struct {
			radiusCm float64
			durMs    int64
		}{radiusCm: v.RadiusCm, durMs: v.DurMs}
	}
	wallSlugs = stringSet(cat.Walls...)
	trapSlugs = stringSet(cat.Traps...)
	reconSlugs = stringSet(cat.Recons...)
	flashSlugs = stringSet(cat.Flashes...)
	mollySlugs = stringSet(cat.Mollies...)
}

// SmokeDurationRangeMs returns the shortest and longest circular smoke
// lifetime declared in abilities.json.
func SmokeDurationRangeMs() (minMs, maxMs int64) {
	have := false
	for _, def := range smokeDefaults {
		if def.durMs <= 0 {
			continue
		}
		if !have || def.durMs < minMs {
			minMs = def.durMs
		}
		if !have || def.durMs > maxMs {
			maxMs = def.durMs
		}
		have = true
	}
	return minMs, maxMs
}

func stringSet(values ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

// classifyUtility copies classifyUtility in src/lib/v2tAdapter.ts: a smoke
// (with High Tide's circle special case) first, then walls and line shapes,
// then the trap, recon, flash and molly slug sets, else "other".
func classifyUtility(slugRaw, shape string) utilityClass {
	slug := normalizeSlug(slugRaw)
	if slug == "high-tide" && shape == "circle" {
		return utilityClass{category: CategorySmoke, defaultRadiusCm: 425, defaultDurMs: 15_000}
	}
	if defaults, ok := smokeDefaults[slug]; ok {
		return utilityClass{category: CategorySmoke, defaultRadiusCm: defaults.radiusCm, defaultDurMs: defaults.durMs}
	}
	if _, ok := wallSlugs[slug]; ok || shape == "line" {
		return utilityClass{category: CategoryWall, defaultDurMs: 14_000}
	}
	if _, ok := trapSlugs[slug]; ok {
		return utilityClass{category: CategoryTrap, defaultRadiusCm: 450, defaultDurMs: 25_000}
	}
	if _, ok := reconSlugs[slug]; ok {
		return utilityClass{category: CategoryRecon, defaultRadiusCm: 480, defaultDurMs: 3_200, losOccluded: true}
	}
	if _, ok := flashSlugs[slug]; ok {
		return utilityClass{category: CategoryFlash, defaultRadiusCm: 350, defaultDurMs: 1_800, subtleRing: true}
	}
	if _, ok := mollySlugs[slug]; ok {
		return utilityClass{category: CategoryMolly, defaultRadiusCm: 450, defaultDurMs: 4_500}
	}
	return utilityClass{category: CategoryOther, defaultRadiusCm: 350, defaultDurMs: 3_000, subtleRing: true}
}

// teamColorHex copies teamColorHex in src/lib/v2tAdapter.ts.
func teamColorHex(side *string, category string) string {
	if category == CategoryMolly {
		if side != nil && *side == "defender" {
			return "#2dd4bf"
		}
		return "#fb923c"
	}
	if side != nil {
		switch *side {
		case "defender":
			return "#1de9b6"
		case "attacker":
			return "#ff4655"
		}
	}
	return "#94a3b8"
}

// mapWinType copies mapWinType in src/lib/v2tAdapter.ts: it normalizes the
// producer's winType to the result strings the UI shows.
func mapWinType(winType *string) *string {
	if winType == nil || *winType == "" {
		return nil
	}
	low := strings.ToLower(*winType)
	var result string
	switch {
	case strings.Contains(low, "defus"):
		result = "defuse"
	case strings.Contains(low, "detonat") || strings.Contains(low, "explod"):
		result = "detonate"
	case strings.Contains(low, "time"):
		result = "time_expired"
	case strings.Contains(low, "elim"):
		result = "elimination"
	default:
		result = low
	}
	return &result
}

// inferPlantSite copies inferPlantSite in src/lib/v2tAdapter.ts: the nearest
// A/B/C "Site" callout within map metadata names the plant site when the
// document does not.
func inferPlantSite(pos []float64, mapAsset *assets.MapAsset) *string {
	if len(pos) < 2 || mapAsset == nil || len(mapAsset.Callouts) == 0 {
		return nil
	}
	bestSite := ""
	bestDist := math.Inf(1)
	for i := range mapAsset.Callouts {
		callout := &mapAsset.Callouts[i]
		switch callout.SuperRegionName {
		case "A", "B", "C":
		default:
			continue
		}
		if callout.RegionName != "Site" {
			continue
		}
		distance := math.Hypot(callout.X-pos[0], callout.Y-pos[1])
		if distance < bestDist {
			bestDist = distance
			bestSite = callout.SuperRegionName
		}
	}
	if bestSite == "" {
		return nil
	}
	return &bestSite
}

// sortedKeys returns m's keys in sorted order, so asset resolution that the
// TypeScript code runs over object insertion order is deterministic here.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
