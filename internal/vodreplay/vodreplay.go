// Package vodreplay converts a tracked VOD analysis into a replay bundle.
//
// It is the last step of the VOD pipeline: internal/vodanalyze produces the
// tracked agent positions of one map, a round splitter cuts those frames into
// rounds, and this package turns both into the unified ReplayBundle shape of
// internal/replay — a bundle directory holding replay.json, summary.json and one
// rounds/rNN.bin movement binary per round.
//
// The output is the same format internal/vrf writes, so replay.Load reads it,
// replay.Validate checks it and the existing viewer draws it without a
// VOD-specific code path. The Side-HUD, kill feed, spike marker and minimap
// supply kills, health, economy, plants/defuses/explosions and smokes; what they
// do not show is left out rather than invented. Pose yaw comes from the minimap
// marker's facing vector when the tracker reports one, and round sides follow
// VALORANT's halftime and overtime swap schedule.
package vodreplay

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

const (
	// DefaultBuyPhaseMs is the freezetime assumed for a StartBuy round with no
	// observed barrier drop: VALORANT's buy phase runs 30 seconds. It is a
	// default, not a measurement; Build reports it as a warning.
	DefaultBuyPhaseMs int64 = 30_000
	// DefaultFrameStepMs is the movement binary's frame step. 40 ms is 25 Hz,
	// the rate every other bundle in the library uses, and replay's sampler
	// interpolates between those frames.
	DefaultFrameStepMs int64 = 40
	// DefaultMaxSampleGapMs is how far a movement frame may sit from the nearest
	// tracked sample. vodanalyze samples at 2 Hz, so five frames is a short
	// occlusion and a longer gap means the track is not in this round at all.
	DefaultMaxSampleGapMs int64 = 2_500

	blankLeadWindowMs int64 = 5_000
	blankLeadBufferMs int64 = 1_000

	// maxRosterPlayers bounds one movement binary's player count. It mirrors
	// the reader's own limit in internal/replay.
	maxRosterPlayers = 64
	// maxMovementFrames bounds one movement binary's frame count, as the reader
	// does: an hour of 1 ms frames, far beyond any real round, while keeping
	// the byte arithmetic overflow-free.
	maxMovementFrames int64 = 3_600_000
)

// Errors callers can match with errors.Is.
var (
	// ErrEmptyAnalysis reports a nil analysis or one with no frames: there is
	// nothing to draw.
	ErrEmptyAnalysis = errors.New("vodreplay: analysis has no frames")
	// ErrNoRounds reports an empty round list. replay refuses a bundle without
	// rounds, so Build refuses to write one.
	ErrNoRounds = errors.New("vodreplay: no rounds")
	// ErrNoPlayers reports an analysis whose frames tracked nobody. replay
	// refuses a bundle without players.
	ErrNoPlayers = errors.New("vodreplay: no tracked players")
	// ErrNoMetadata reports nil asset metadata: the map's calibration
	// multipliers cannot be resolved without it.
	ErrNoMetadata = errors.New("vodreplay: asset metadata is required to resolve the map")
	// ErrUnknownMap reports a map name that the asset metadata does not
	// describe.
	ErrUnknownMap = errors.New("vodreplay: map not found in asset metadata")
	// ErrNoOutputDir reports an empty Options.Dir.
	ErrNoOutputDir = errors.New("vodreplay: output directory is required")
	// ErrRoundTooLong reports a round whose movement window exceeds what the
	// binary format can describe.
	ErrRoundTooLong = errors.New("vodreplay: round is too long for a movement binary")
	// ErrTooManyPlayers reports a tracked roster larger than the bundle's
	// replay.RosterSize player slots (the movement binary itself allows 64).
	ErrTooManyPlayers = errors.New("vodreplay: too many tracked players for the bundle")
)

// Options describes one bundle build.
type Options struct {
	// Dir is the bundle directory Build writes into. It is created when
	// missing and required.
	Dir string

	// ReplayID, MatchID, Branch and TimestampUTC are copied into the bundle.
	// SourceVODURL and SourceVODStartSec are the VOD page and the start offset
	// on the VOD clock, copied into the bundle for the in-app preview pane.
	ReplayID          string
	MatchID           string
	Branch            string
	TimestampUTC      string
	SourceVODURL      string
	SourceVODStartSec float64

	// BuyPhaseMs is the freezetime assumed for a StartBuy round that carries
	// no observed barrier drop of its own. Zero selects DefaultBuyPhaseMs;
	// negative selects 0. Other start kinds are already live.
	BuyPhaseMs int64
	// FrameStepMs is the movement binary's frame step. Zero selects
	// DefaultFrameStepMs.
	FrameStepMs int64
	// MaxSampleGapMs is how far a movement frame may sit from the nearest
	// tracked sample. Zero selects DefaultMaxSampleGapMs.
	MaxSampleGapMs int64

	// MapImage is the minimap texture Build derives the walkable grid from.
	// The grid routes interpolated positions around walls instead of through
	// them. When MapImage is nil and Store is non-nil, the texture is loaded
	// from the asset store; a texture that cannot be loaded leaves the grid
	// unset, which keeps the straight-line interpolation.
	MapImage image.Image
	// Store loads the map minimap when MapImage is nil.
	Store *assets.Store

	RosterPlayers      []RosterPlayer
	TeamAFirstHalfSide string
	CardEconomies      []CardEconomySample
}

type RosterPlayer struct {
	Name  string
	Team  string
	Agent string
}

type CardEconomySample struct {
	TMs    int64
	Shield [replay.RosterSize]int
	Money  [replay.RosterSize]int
}

// Build converts a tracked VOD analysis and its round boundaries into a replay
// bundle, writes it to Options.Dir and returns it.
//
// The written directory holds replay.json (the ReplayBundle), summary.json (the
// counts the library lists it by) and one rounds/rNN.bin per round. Every file
// is created with a temporary file and a rename, and replay.json is written
// last, so a reader never sees a manifest that names movement binaries which do
// not exist yet.
//
// Round times and frame times must be on the same clock: both are milliseconds
// from the start of the analyzed range, which is what internal/vodanalyze
// reports and what the round splitter measures on. A round whose EndMs is not
// after its StartMs is clamped to a 1 ms window and reported as a warning
// instead of failing the whole build, because replay refuses a bundle where one
// round has no duration.
//
// The returned bundle has Dir set, so Bundle.PoseAt and Bundle.ValidateMovements
// work immediately. Build does not run replay.Validate: the caller decides
// whether the recoverable anomalies in Bundle.Warnings should block.
func Build(analysis *vodanalyze.Analysis, roundInput []rounds.Round, meta *assets.Metadata, opts Options) (*replay.Bundle, error) {
	if analysis == nil || len(analysis.Frames) == 0 {
		return nil, ErrEmptyAnalysis
	}
	if len(roundInput) == 0 {
		return nil, ErrNoRounds
	}
	if meta == nil {
		return nil, ErrNoMetadata
	}
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return nil, ErrNoOutputDir
	}
	mapAsset := replay.ResolveMapAsset(analysis.MapName, meta)
	if mapAsset == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownMap, analysis.MapName)
	}

	cfg := buildConfig{
		mapAsset:  mapAsset,
		nav:       newNavGrid(resolveMapImage(opts, analysis.MapName)),
		frameStep: opts.FrameStepMs,
		maxGap:    opts.MaxSampleGapMs,
		buyPhase:  opts.BuyPhaseMs,
	}
	if cfg.frameStep <= 0 {
		cfg.frameStep = DefaultFrameStepMs
	}
	if cfg.maxGap <= 0 {
		cfg.maxGap = DefaultMaxSampleGapMs
		if analysis.FPS > 0 {
			if gap := int64(math.Ceil(3.5 * 1000.0 / analysis.FPS)); gap > cfg.maxGap {
				cfg.maxGap = gap
			}
		}
	}
	if cfg.buyPhase == 0 {
		cfg.buyPhase = DefaultBuyPhaseMs
	}
	if cfg.buyPhase < 0 {
		cfg.buyPhase = 0
	}

	warnings := &warningList{}
	players, tracks := buildRoster(analysis, meta, warnings, roundInput)
	if len(players) == 0 {
		return nil, ErrNoPlayers
	}
	if err := checkBundleRoster(players); err != nil {
		return nil, err
	}
	defaultCustomNames := applyVLRPlayerNames(players, opts.RosterPlayers, opts.TeamAFirstHalfSide)
	cfg.players = players

	if len(players) != replay.RosterSize {
		// replay.Validate reports this too, but the caller should see it
		// before the bundle is written: the viewer draws a partial roster.
		warnings.add("the analysis tracked %d agents; a full round has %d", len(players), replay.RosterSize)
	}
	bundleRounds, startKinds := buildRoundsWithStartKinds(roundInput, cfg.buyPhase, opts.BuyPhaseMs == 0, tracks, warnings)
	cfg.ultByRound = buildUltTelemetry(analysis, bundleRounds, players)
	duration := bundleDuration(analysis, bundleRounds)
	if duration <= 0 {
		duration = 1
	}
	hpTimeline, kills, plantedEvents, deathByRound := fuseSideHUDEvents(analysis, bundleRounds, players, tracks, mapAsset, cfg.buyPhase, startKinds, warnings)
	cfg.deathByRound = deathByRound
	economyTimeline := fuseCardEconomy(opts.CardEconomies, analysis, bundleRounds, players, deathByRound, &hpTimeline)
	carrierTimeline := buildSpikeCarrierTimeline(analysis, bundleRounds, players, tracks, plantedEvents, deathByRound, mapAsset)
	smokeAbilities := buildMinimapSmokes(analysis, bundleRounds, players, duration, mapAsset)
	abilityChargeTimeline := []replay.AbilityChargeChange{}
	allAbilities := smokeAbilities
	if len(analysis.Utilities) > 0 || len(analysis.AbilityChargeDrops) > 0 {
		fusedAbilities, fusedCharges := fuseVODUtilities(analysis, bundleRounds, players, tracks, mapAsset)
		if len(fusedCharges) > 0 {
			abilityChargeTimeline = fusedCharges
		}
		if len(fusedAbilities) > 0 {
			allAbilities = mergeFusedAndSmokeAbilities(fusedAbilities, smokeAbilities)
		}
	}

	bundle := &replay.Bundle{
		Version:      replay.BundleVersion,
		ReplayID:     resolveReplayID(opts.ReplayID, mapAsset),
		MatchID:      opts.MatchID,
		Branch:       opts.Branch,
		MapURL:       mapAsset.MapURL,
		DurationMs:   duration,
		TimestampUTC: opts.TimestampUTC,
		Players:      players,
		Rounds:       bundleRounds,
		// Unobserved timelines stay non-nil so replay.json carries [] rather
		// than null, the same shape a vrf bundle has.
		Kills:                 kills,
		Damages:               []replay.DamageEvent{},
		Shots:                 []replay.ShotEvent{},
		HpTimeline:            hpTimeline,
		WeaponTimeline:        []replay.WeaponChange{},
		AmmoTimeline:          []replay.AmmoChange{},
		EconomyTimeline:       economyTimeline,
		AbilityChargeTimeline: abilityChargeTimeline,
		Abilities:             allAbilities,
		GroundVolumes:         []replay.GroundVolumeInstance{},
		StatusEffects:         []replay.StatusEffectInterval{},
		MapDoors:              []replay.MapDoor{},
		Spike: replay.SpikeTimeline{
			CarrierTimeline:  carrierTimeline,
			ProgressTimeline: []replay.SpikeProgressPoint{},
			PlantedEvents:    plantedEvents,
		},
		DefaultCustomNames: defaultCustomNames,
	}
	if url := strings.TrimSpace(opts.SourceVODURL); url != "" {
		bundle.SourceVODURL = url
		bundle.SourceVODStartSec = opts.SourceVODStartSec
	}

	if err := writeBundle(dir, bundle, tracks, cfg, warnings); err != nil {
		return nil, err
	}
	bundle.Source = library.SourceVLRR
	bundle.SetDir(dir)
	bundle.Warnings = append(bundle.Warnings, warnings.list()...)
	return bundle, nil
}

// buildConfig is Options after defaulting plus the resolved map asset.
type buildConfig struct {
	mapAsset     *assets.MapAsset
	nav          *navGrid
	players      []replay.Player
	frameStep    int64
	maxGap       int64
	buyPhase     int64
	deathByRound []map[int]int64
	ultByRound   []map[int]*ultRoundTelemetry
}

// resolveMapImage returns the caller's map texture, or the map's minimap from
// the asset store when only the store was supplied. A load failure is not fatal:
// the build then runs without a walkable grid.
func resolveMapImage(opts Options, mapName string) image.Image {
	if opts.MapImage != nil {
		return opts.MapImage
	}
	if opts.Store == nil {
		return nil
	}
	img, err := minimap.LoadMapIcon(opts.Store, mapName)
	if err != nil {
		return nil
	}
	return img
}

// agentVote counts how often the detector named one agent for one track and
// sums the scores of those detections.
type agentVote struct {
	count int
	score float64
}

// buildRoster assigns one bundle player per tracked agent ID, in the order the
// IDs first appear, and collects each player's normalised positions for the
// movement binaries. Slots are the player indices, which is what the movement
// binary's per-frame player order and every timeline slot field mean.
//
// The detector can name a different agent in different frames of one track: a
// partially occluded marker, or one wrong template match. Each track gets the
// label it carries in most of its frames, with the summed score only breaking a
// tie, so one confident misread cannot rename a player. A frame's marker role
// is the side it plays in that round, so the start team undoes the halftime or
// overtime swap of the containing round. Two players of one side still carrying
// the same agent is reported as a warning: a VALORANT team picks an agent at
// most once, and the duplicates get a " (2)" suffix that shows the ambiguity
// instead of inventing a different agent.
func buildRoster(analysis *vodanalyze.Analysis, meta *assets.Metadata, warnings *warningList, roundInput []rounds.Round) ([]replay.Player, [][]trackPoint) {
	slotOf := make(map[string]int)
	players := make([]replay.Player, 0, replay.RosterSize)
	tracks := make([][]trackPoint, 0, replay.RosterSize)
	votes := make([]map[string]*agentVote, 0, replay.RosterSize)
	startTeamVotes := make([]map[string]int, 0, replay.RosterSize)
	sideWindows := roundSideWindows(roundInput)

	for _, frame := range analysis.Frames {
		for _, agent := range frame.Agents {
			id := strings.TrimSpace(agent.ID)
			if id == "" {
				continue
			}
			slot, seen := slotOf[id]
			if !seen {
				slot = len(players)
				slotOf[id] = slot
				players = append(players, replay.Player{Subject: id, Slot: slot})
				tracks = append(tracks, nil)
				votes = append(votes, nil)
				startTeamVotes = append(startTeamVotes, nil)
			}
			if slug := strings.TrimSpace(agent.Agent); slug != "" {
				if votes[slot] == nil {
					votes[slot] = make(map[string]*agentVote, 4)
				}
				vote := votes[slot][slug]
				if vote == nil {
					vote = &agentVote{}
					votes[slot][slug] = vote
				}
				vote.count++
				if isFinite(agent.Score) {
					vote.score += agent.Score
				}
			}
			if role := strings.TrimSpace(agent.Role); role != "" {
				if side := startTeamSideAt(role, frame.TMs, sideWindows); side != "" {
					if startTeamVotes[slot] == nil {
						startTeamVotes[slot] = make(map[string]int, 2)
					}
					startTeamVotes[slot][side]++
				}
			}
			if !isFinite(agent.X) || !isFinite(agent.Y) {
				continue
			}
			tracks[slot] = append(tracks[slot], trackPoint{tMs: frame.TMs, u: agent.X, v: agent.Y, viewDX: agent.ViewDX, viewDY: agent.ViewDY, viewConf: agent.ViewConf})
		}
	}

	for i := range players {
		players[i].DeveloperName = mostVotedAgent(votes[i])
		players[i].StartTeam = mostVotedRole(startTeamVotes[i])
		resolvePlayerAgent(&players[i], meta)
	}
	disambiguateDuplicateAgents(players, warnings)
	for i := range players {
		sort.SliceStable(tracks[i], func(a, b int) bool { return tracks[i][a].tMs < tracks[i][b].tMs })
	}
	return players, tracks
}

// mostVotedAgent returns the agent the detector reported most often for one
// track; the summed score and then the slug break a count tie.
func mostVotedAgent(votes map[string]*agentVote) string {
	best := ""
	var bestVote *agentVote
	for slug, vote := range votes {
		if bestVote == nil {
			best, bestVote = slug, vote
			continue
		}
		better := false
		switch {
		case vote.count != bestVote.count:
			better = vote.count > bestVote.count
		case vote.score != bestVote.score:
			better = vote.score > bestVote.score
		default:
			better = slug < best
		}
		if better {
			best, bestVote = slug, vote
		}
	}
	return best
}

// mostVotedRole returns the most frequent label in votes, with a lexicographic
// tie-break for determinism.
func mostVotedRole(votes map[string]int) string {
	best, bestCount := "", 0
	for role, count := range votes {
		switch {
		case count > bestCount:
			best, bestCount = role, count
		case count == bestCount && role < best:
			best = role
		}
	}
	return best
}

// disambiguateDuplicateAgents reports same-side players carrying the same agent
// label and marks the duplicates (" (2)") in their display names. One team picks
// each agent at most once, so at least one label is wrong; the bundle is still
// written because its positions are real and the players stay separate, while
// the first player keeps the plain most-voted name.
func disambiguateDuplicateAgents(players []replay.Player, warnings *warningList) {
	type group struct {
		indices []int
		label   string
	}
	groups := make(map[string]*group, len(players))
	order := make([]string, 0, len(players))
	for i := range players {
		label := strings.TrimSpace(players[i].DeveloperName)
		if label == "" {
			continue
		}
		key := duplicateAgentKey(players[i].StartTeam, strings.ToLower(label))
		g, ok := groups[key]
		if !ok {
			g = &group{label: label}
			groups[key] = g
			order = append(order, key)
		}
		g.indices = append(g.indices, i)
	}
	for _, key := range order {
		g := groups[key]
		if len(g.indices) < 2 {
			continue
		}
		marked := make([]string, 0, len(g.indices)-1)
		for n, idx := range g.indices[1:] {
			player := &players[idx]
			suffix := fmt.Sprintf(" (%d)", n+2)
			if player.AgentName != "" {
				player.AgentName += suffix
			} else {
				player.DeveloperName += suffix
			}
			marked = append(marked, fmt.Sprintf("%q", strings.TrimSpace(player.AgentName)))
		}
		warnings.add("the roster has %d %s players labelled %q: the detector cannot tell them apart; the duplicates are displayed as %s",
			len(g.indices), sideLabel(players[g.indices[0]].StartTeam), g.label, strings.Join(marked, ", "))
	}
}

// duplicateAgentKey scopes a duplicate check to one side of the roster.
func duplicateAgentKey(team, slug string) string {
	return team + "\x00" + slug
}

// sideLabel names a start team in a warning.
func sideLabel(team string) string {
	if team == "" {
		return "unassigned-side"
	}
	return team
}

// resolvePlayerAgent fills the agent identity fields from the asset metadata so
// the viewer shows a portrait and a display name rather than a slug.
func resolvePlayerAgent(player *replay.Player, meta *assets.Metadata) {
	slug := strings.TrimSpace(player.DeveloperName)
	if slug == "" {
		return
	}
	agent := replay.ResolveAgentAsset(slug, meta)
	if agent == nil {
		player.AgentName = slug
		player.DeveloperName = slug
		return
	}
	player.AgentUUID = agent.UUID
	player.AgentName = agent.DisplayName
	player.DeveloperName = agent.DeveloperName
}

// startTeamOf maps a minimap marker role to the bundle's start-team label.
func startTeamOf(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "atk", "attack", "attacker":
		return "attacker"
	case "def", "defense", "defence", "defender":
		return "defender"
	default:
		return ""
	}
}

// buildRounds maps the detected rounds onto the bundle shape, in start order so
// replay's round lookup stays correct. A video-start round may get a buy phase.
func buildRounds(input []rounds.Round, buyPhase int64, estimateBuy bool, tracks [][]trackPoint, warnings *warningList) []replay.Round {
	out, _ := buildRoundsWithStartKinds(input, buyPhase, estimateBuy, tracks, warnings)
	return out
}

func buildRoundsWithStartKinds(input []rounds.Round, buyPhase int64, estimateBuy bool, tracks [][]trackPoint, warnings *warningList) ([]replay.Round, []rounds.StartKind) {
	ordered := make([]rounds.Round, len(input))
	copy(ordered, input)
	orderedBefore := false
	for i := 1; i < len(ordered); i++ {
		if ordered[i].StartMs < ordered[i-1].StartMs {
			orderedBefore = true
			break
		}
	}
	if orderedBefore {
		warnings.add("rounds were not in start-time order; they were sorted, because replay's round lookup is a binary search")
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].StartMs < ordered[j].StartMs })
	}

	out := make([]replay.Round, 0, len(ordered))
	kinds := make([]rounds.StartKind, 0, len(ordered))
	for i, round := range ordered {
		resetMs := round.StartMs
		if resetMs < 0 {
			warnings.add("round %d starts at %d ms; clamped to 0", i, resetMs)
			resetMs = 0
		}
		endMs := round.EndMs
		if endMs <= resetMs {
			warnings.add("round %d ends at %d ms, not after its start %d ms; clamped to a 1 ms window",
				i, round.EndMs, resetMs)
			endMs = resetMs + 1
		}
		if i == 0 && round.StartKind == rounds.StartStream {
			if trimmed := leadingBlankResetMs(resetMs, endMs, tracks); trimmed > resetMs {
				resetMs = trimmed
				if endMs <= resetMs {
					endMs = resetMs + 1
				}
			}
		}
		number := round.Number
		if number <= 0 {
			number = i + 1
		}
		buyEndMs := resolveBuyEndMs(round, resetMs, endMs, buyPhase)
		if estimateBuy && round.BuyEndMs <= resetMs && round.StartKind == rounds.StartBuy {
			warnings.add("buyEndMs was estimated as round start + %d ms: the round input carries no buy timing",
				buyPhase)
		}
		if round.StartKind == rounds.StartStream && buyEndMs == resetMs && buyPhase > 0 &&
			endMs-resetMs > replay.DefaultRoundMs {
			buyEndMs = minI64(resetMs+buyPhase, endMs)
			warnings.add("round %d starts with the video %d ms before its end; its buy phase was estimated as %d ms so the barrier drop stays visible",
				number, endMs-resetMs, buyEndMs-resetMs)
		}
		kinds = append(kinds, round.StartKind)
		// The round detector's confidence is a heuristic, not a probability,
		// and it is not part of the bundle shape. Keep a low one visible so a
		// caller does not mistake a guessed boundary or result for a measured
		// one.
		if round.Confidence < 0.5 {
			warnings.add("round %d is estimated: the round detector reported confidence %.2f, below 0.50",
				number, round.Confidence)
		}
		atkStart := "attacker"
		swapped := rounds.SideSwappedForRound(number)
		if swapped {
			atkStart = "defender"
		}
		sideSwitch := number > 1 && swapped != rounds.SideSwappedForRound(number-1)
		winSide := winningSideForRound(round.Winner, atkStart)
		out = append(out, replay.Round{
			Index:              i,
			RoundNumber:        number - 1,
			ResetMs:            resetMs,
			StartMs:            resetMs,
			BuyEndMs:           buyEndMs,
			EndMs:              endMs,
			SideSwitch:         sideSwitch,
			AttackerStartTeam:  atkStart,
			WinningSide:        winSide,
			ScoreDefenderStart: round.ScoreDef,
			ScoreAttackerStart: round.ScoreAtk,
			MovementFile:       fmt.Sprintf("rounds/r%02d.bin", i),
		})
	}
	return out, kinds
}

func resolveBuyEndMs(round rounds.Round, resetMs, endMs, buyPhase int64) int64 {
	switch {
	case round.BuyEndMs > resetMs:
		return minI64(round.BuyEndMs, endMs)
	case round.StartKind == rounds.StartBuy:
		return minI64(resetMs+buyPhase, endMs)
	default:
		return resetMs
	}
}

func leadingBlankResetMs(resetMs, endMs int64, tracks [][]trackPoint) int64 {
	if endMs-resetMs <= blankLeadWindowMs {
		return resetMs
	}
	firstObsMs := int64(0)
	haveObs := false
	for _, track := range tracks {
		for _, point := range track {
			if !haveObs || point.tMs < firstObsMs {
				firstObsMs = point.tMs
				haveObs = true
			}
		}
	}
	if !haveObs {
		return resetMs
	}
	for _, track := range tracks {
		for _, point := range track {
			if point.tMs >= resetMs && point.tMs < resetMs+blankLeadWindowMs {
				return resetMs
			}
		}
	}
	if firstObsMs < resetMs+blankLeadWindowMs || firstObsMs >= endMs-blankLeadWindowMs {
		return resetMs
	}
	trimmed := firstObsMs - blankLeadBufferMs
	if trimmed <= resetMs {
		return resetMs
	}
	return trimmed
}

func minI64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func winningSideForRound(winner, attackerStartTeam string) *string {
	side := winningSide(winner)
	if side == nil || attackerStartTeam != "defender" {
		return side
	}
	flipped := oppositeStartTeam(*side)
	if flipped == "" {
		return side
	}
	return &flipped
}

// winningSide normalizes a round winner label to the bundle's side vocabulary.
func winningSide(winner string) *string {
	var side string
	switch strings.ToLower(strings.TrimSpace(winner)) {
	case "atk", "attack", "attacker":
		side = "attacker"
	case "def", "defense", "defence", "defender":
		side = "defender"
	default:
		return nil
	}
	return &side
}

// bundleDuration is the replay's length: the end of its last round, extended to
// the last analyzed frame.
func bundleDuration(analysis *vodanalyze.Analysis, rounds []replay.Round) int64 {
	var end int64
	for i := range analysis.Frames {
		if analysis.Frames[i].TMs > end {
			end = analysis.Frames[i].TMs
		}
	}
	for i := range rounds {
		if rounds[i].EndMs > end {
			end = rounds[i].EndMs
		}
	}
	return end
}

// resolveReplayID returns the caller's ID, or a map-derived one.
func resolveReplayID(requested string, mapAsset *assets.MapAsset) string {
	if id := strings.TrimSpace(requested); id != "" {
		return id
	}
	name := strings.ToLower(strings.TrimSpace(mapAsset.DisplayName))
	if name == "" {
		return "vod"
	}
	name = strings.Join(strings.Fields(name), "-")
	return "vod-" + name
}

// isFinite reports whether v is a real number a float32 can hold.
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= math.MaxFloat32
}

// warningList collects Build's warnings, dropping duplicates so a repeated
// per-round condition is reported once.
type warningList struct {
	items []string
	seen  map[string]bool
}

// add records one warning.
func (w *warningList) add(format string, args ...any) {
	if w == nil {
		return
	}
	message := fmt.Sprintf(format, args...)
	if w.seen == nil {
		w.seen = make(map[string]bool)
	}
	if w.seen[message] {
		return
	}
	w.seen[message] = true
	w.items = append(w.items, message)
}

// list returns the collected warnings, or nil.
func (w *warningList) list() []string {
	if w == nil || len(w.items) == 0 {
		return nil
	}
	out := make([]string, len(w.items))
	copy(out, w.items)
	return out
}
