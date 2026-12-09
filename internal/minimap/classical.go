package minimap

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
)

const (
	defaultPad          = 24
	defaultCropFraction = 0.72
	referenceSize       = 415.0

	// MinFaceScore is the face NCC floor every marker candidate must clear.
	// The dark spectate palette scores wall texture weakly against agent
	// icons, so it sits above v2t's 0.28 face floor.
	MinFaceScore = 0.34
	// StrongFaceScore lets a weak ring pass when the face clears it.
	StrongFaceScore = 0.40
	// Ring NCC floors, including the spectated white-ring overrides.
	minRingScore     = 0.12
	minRingWithFace  = 0.16
	minSpectatedRing = 0.03
	minWhiteRing     = 0.10
	ringBonusWeight  = 0.35
	ringBonusCap     = 0.5
	maxPeaksPerAgent = 8
	nmsBaseDistance  = 8

	// defaultMaxCandidates bounds one Detect result to the ten markers of a
	// full VALORANT round. The detector only guesses a line-up, so a caller
	// with a larger roster can raise ClassicalConfig.MaxCandidates.
	defaultMaxCandidates = 10
	// sameAgentSeparationFraction is the minimum distance between two
	// candidates of one (role, agent) pair, as a fraction of the minimap edge.
	// Markers stack normally in VALORANT, so proximity never proves that two
	// candidates are the same player; the real invariant is one unique agent
	// per team, and this floor only merges one marker's duplicate peaks.
	sameAgentSeparationFraction = 0.06
)

// ClassicalConfig configures the Pure Go classical detector. The caller owns
// the frame layout (Transform), the players in the match, and the decoded
// assets; the detector owns the thresholds.
type ClassicalConfig struct {
	// Transform is the minimap slot in frame coordinates.
	Transform Transform
	// AgentIcons maps agent slug to a decoded icon (the minimap portrait when
	// available, otherwise the agent card). Missing icons skip that template.
	AgentIcons map[string]image.Image
	// AttackAgents and DefenseAgents list the agent slugs whose markers are
	// detected. The detector has no per-frame team update: construct a new
	// detector when the line-up changes.
	AttackAgents  []string
	DefenseAgents []string
	// SpectatedRole/SpectatedAgent enable v2t's white-ring handling for the
	// player currently being spectated.
	SpectatedRole  string
	SpectatedAgent string
	// Background is an optional static/median frame used for v2t's foreground
	// difference gate. When nil only the local-contrast gate is applied.
	Background image.Image
	// Map is the official minimap texture. Its alpha channel builds the
	// playable-area mask. When nil the whole ROI is treated as playable.
	Map image.Image
	// Pad is the default padding around the transform rect for callers that
	// use Transform.ROI. Detect receives the ROI explicitly.
	Pad int
	// CropFraction is the central fraction of each icon used as the face
	// template. Zero selects v2t's 0.72.
	CropFraction float64
	// MaxCandidates bounds one Detect result. Zero selects
	// defaultMaxCandidates (10, a full round); negative values are rejected.
	// A (role, agent) pair may contribute two candidates when the same agent
	// is picked by both teams, so this caps a caller that configures more
	// agent templates than a round can show.
	MaxCandidates int
}

// ClassicalDetector is the Pure Go counterpart of v2t's MinimapDetector.
type ClassicalDetector struct {
	scale         float64
	transform     Transform
	iconSize      int
	innerSize     int
	templates     map[string]*template
	variants      map[string][]*template
	missing       []string
	attack        []string
	defense       []string
	specRole      string
	specAgent     string
	ringRIn       float64
	ringROut      float64
	centerR       float64
	nmsDist       int
	nmsRadius     int
	mergeDist     float64
	view          *viewCone
	mapAlpha      *floatImage
	background    *rgbImage
	backgroundOK  bool
	pad           int
	maxCandidates int
	// sameAgentDistance is the minimum separation, in frame pixels, between
	// two kept candidates of one (role, agent) pair.
	sameAgentDistance float64
}

var _ Detector = (*ClassicalDetector)(nil)

// NewClassicalDetector validates and precomputes the detector. All work that
// does not depend on a frame (templates, ring kernels, view bins, resized map
// alpha) happens here.
func NewClassicalDetector(cfg ClassicalConfig) (*ClassicalDetector, error) {
	transform, err := mustPositiveTransform(cfg.Transform)
	if err != nil {
		return nil, err
	}
	if cfg.Pad < 0 {
		return nil, fmt.Errorf("minimap: pad %d is negative", cfg.Pad)
	}
	cropFraction := cfg.CropFraction
	if cropFraction == 0 {
		cropFraction = defaultCropFraction
	}
	if !(cropFraction > 0 && cropFraction <= 1) {
		return nil, fmt.Errorf("minimap: crop fraction %g is outside (0, 1]", cropFraction)
	}
	maxCandidates := cfg.MaxCandidates
	if maxCandidates == 0 {
		maxCandidates = defaultMaxCandidates
	}
	if maxCandidates < 0 {
		return nil, fmt.Errorf("minimap: max candidates %d is negative", cfg.MaxCandidates)
	}

	d := &ClassicalDetector{
		scale:         float64(transform.Size) / referenceSize,
		transform:     transform,
		templates:     make(map[string]*template),
		variants:      make(map[string][]*template),
		specRole:      cfg.SpectatedRole,
		specAgent:     cfg.SpectatedAgent,
		pad:           cfg.Pad,
		maxCandidates: maxCandidates,
	}
	if d.pad == 0 {
		d.pad = defaultPad
	}
	d.attack = sortedUnique(cfg.AttackAgents)
	d.defense = sortedUnique(cfg.DefenseAgents)

	// ~13 px face icon at size=415, kept odd so the template has a centre.
	rawIcon := int(math.RoundToEven(13 * d.scale))
	if rawIcon < 9 {
		rawIcon = 9
	}
	if rawIcon%2 == 0 {
		rawIcon++
	}
	d.iconSize = rawIcon
	d.innerSize = rawIcon - 2

	for _, slug := range unionSorted(d.attack, d.defense) {
		icon := cfg.AgentIcons[slug]
		if icon == nil {
			d.missing = append(d.missing, slug)
			continue
		}
		scales, err := newTemplateScales(icon, d.iconSize, d.innerSize, cropFraction)
		if err != nil {
			return nil, fmt.Errorf("minimap: build template for %s: %w", slug, err)
		}
		d.variants[slug] = scales
		d.templates[slug] = scales[0]
	}
	if len(d.templates) == 0 && len(d.missing) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrMissingAgentIcon, strings.Join(d.missing, ", "))
	}
	d.attack = filterAgentTemplates(d.attack, d.templates)
	d.defense = filterAgentTemplates(d.defense, d.templates)

	// v2t's donut kernel: annulus 5.5..9.0 * scale, centre disk 3.5 * scale.
	d.ringRIn = 5.5 * d.scale
	d.ringROut = 9.0 * d.scale
	d.centerR = 3.5 * d.scale
	d.nmsDist = 6
	if scaled := int(math.RoundToEven(nmsBaseDistance * d.scale)); scaled > d.nmsDist {
		d.nmsDist = scaled
	}
	d.nmsRadius = d.nmsDist / 2
	d.mergeDist = 4.5 * d.scale
	// The pair's second slot is reserved for a marker farther than the
	// duplicate-peak merge distance; the fraction sets a practical floor on
	// top of that distance.
	d.sameAgentDistance = sameAgentSeparationFraction * float64(transform.Size)
	if floor := 2 * d.mergeDist; d.sameAgentDistance < floor {
		d.sameAgentDistance = floor
	}

	d.view = newViewCone(d.scale)

	if cfg.Map != nil {
		alpha := alphaMask01(cfg.Map)
		rot := rotateFloatCW(alpha, transform.RotK)
		d.mapAlpha = resizeArea(rot, transform.Size, transform.Size)
	}
	if cfg.Background != nil {
		d.background = rgbFromImageRegion(cfg.Background, cfg.Background.Bounds())
		d.backgroundOK = true
	}
	return d, nil
}

// ROI returns the configured minimap slot expanded by the detector's pad. It is
// the usual ROI to pass to Detect.
func (d *ClassicalDetector) ROI() image.Rectangle { return d.transform.ROI(d.pad) }

// Detect runs the classical pipeline on one frame and ROI. Attack candidates
// come before defense candidates; within a role the order is score-descending.
func (d *ClassicalDetector) Detect(frame image.Image, roi image.Rectangle) ([]Candidate, error) {
	clamped, err := checkROI(frame, roi)
	if err != nil {
		return nil, err
	}
	crop := rgbFromImageRegion(frame, clamped)
	w, h := crop.w, crop.h
	if w == 0 || h == 0 {
		return nil, nil
	}
	n := w * h
	hue, sat, val := crop.hsv()

	// Background crop in the same local coordinate space as crop.
	var bgR, bgG, bgB []uint8
	if d.backgroundOK {
		bx := clamped.Min.X - frame.Bounds().Min.X
		by := clamped.Min.Y - frame.Bounds().Min.Y
		if bx < 0 || by < 0 || bx+w > d.background.w || by+h > d.background.h {
			return nil, ErrBackgroundMismatch
		}
		bg := d.background.crop(bx, by, w, h)
		bgR, bgG, bgB = bg.r, bg.g, bg.b
	}

	// Playable/floor mask from the map alpha, pasted at the transform slot.
	floor := make([]bool, n)
	playable := make([]bool, n)
	if d.mapAlpha != nil {
		canvas := make([]float32, n)
		ox := d.transform.X0 - clamped.Min.X
		oy := d.transform.Y0 - clamped.Min.Y
		for y := 0; y < d.transform.Size; y++ {
			fy := oy + y
			if fy < 0 || fy >= h {
				continue
			}
			row := fy * w
			for x := 0; x < d.transform.Size; x++ {
				fx := ox + x
				if fx < 0 || fx >= w {
					continue
				}
				canvas[row+fx] = d.mapAlpha.px[y*d.transform.Size+x]
			}
		}
		dilated := maxFilter(canvas, w, h, 10)
		for i := range floor {
			floor[i] = canvas[i] > 0.3
			playable[i] = dilated[i] > 0.1
		}
	} else {
		for i := range floor {
			floor[i] = true
			playable[i] = true
		}
	}

	// HSV ring masks.
	rings := computeRingField(crop, hue, sat, val, playable, d.ringRIn, d.ringROut, d.centerR)

	// Foreground difference from the static background + local contrast.
	diff := make([]float32, n)
	for i := 0; d.backgroundOK && i < n; i++ {
		dr := math.Abs(float64(crop.r[i]) - float64(bgR[i]))
		dg := math.Abs(float64(crop.g[i]) - float64(bgG[i]))
		db := math.Abs(float64(crop.b[i]) - float64(bgB[i]))
		diff[i] = float32((dr + dg + db) / 3)
	}
	fgDiff := boxFilter(diff, w, h, d.iconSize)

	varAvg := make([]float32, n)
	planes := [3][]uint8{crop.r, crop.g, crop.b}
	for c := 0; c < 3; c++ {
		vals := make([]float32, n)
		sq := make([]float32, n)
		for i, v := range planes[c] {
			f := float32(v)
			vals[i] = f
			sq[i] = f * f
		}
		mean := boxFilter(vals, w, h, d.iconSize)
		meanSq := boxFilter(sq, w, h, d.iconSize)
		for i := 0; i < n; i++ {
			v := meanSq[i] - mean[i]*mean[i]
			if v < 0 {
				v = 0
			}
			varAvg[i] += v
		}
	}
	baseValid := make([]bool, n)
	validIdx := make([]int32, 0, n/8)
	for i := 0; i < n; i++ {
		std := math.Sqrt(float64(varAvg[i]) / 3)
		fg := std >= 27
		if d.backgroundOK && fgDiff[i] < 18 {
			fg = false
		}
		baseValid[i] = playable[i] && fg
		if baseValid[i] {
			validIdx = append(validIdx, int32(i))
		}
	}

	// Dense face NCC, evaluated only where the foreground gate can accept a
	// peak. Candidate neighbourhoods are filled on demand later.
	faceMaps := make(map[string]*floatImage)
	for _, slug := range unionSorted(d.attack, d.defense) {
		tmpl := d.templates[slug]
		fmap := newFloatImage(w, h, float32(math.NaN()))
		for _, idx := range validIdx {
			x := int(idx) % w
			y := int(idx) / w
			fmap.px[idx] = float32(nccAt(crop, tmpl, x, y))
		}
		faceMaps[slug] = fmap
	}

	// View-cone energy map.
	coneEnergy := make([]float32, n)
	for i := 0; i < n; i++ {
		if !floor[i] {
			continue
		}
		bgV := 0.0
		if d.backgroundOK {
			bgV = float64(max3(int(bgR[i]), int(bgG[i]), int(bgB[i])))
		}
		dv := float64(val[i]) - bgV
		if dv <= 0 {
			continue
		}
		s := float64(sat[i]) / 85
		coneEnergy[i] = float32(dv * math.Exp(-s*s))
	}

	originX, originY := clamped.Min.X, clamped.Min.Y
	atkRaw := d.extractRole(RoleAttack, d.attack, faceMaps, rings.atk, rings.defDil, rings.white,
		baseValid, rings.atkMask, coneEnergy, crop, originX, originY)
	defRaw := d.extractRole(RoleDefense, d.defense, faceMaps, rings.def, rings.atkDil, rings.white,
		baseValid, rings.defMask, coneEnergy, crop, originX, originY)
	atk := suppressCrossTeamBleed(atkRaw, defRaw, d.scale)
	def := suppressCrossTeamBleed(defRaw, atkRaw, d.scale)

	out := make([]Candidate, 0, len(atk)+len(def))
	out = append(out, atk...)
	out = append(out, def...)
	return d.limitCandidates(out), nil
}

// limitCandidates enforces Detect's output contract: at most two candidates per
// (role, agent) pair, and only when they are spatially apart, then at most
// maxCandidates overall. A single frame can otherwise report one weak peak per
// icon template per wall edge, which the tracker would turn into dozens of IDs.
//
// Two candidates of one pair are both real when both teams picked the same
// agent: the minimap then shows two markers with the same icon, and the old
// one-per-pair rule silently deleted whichever marker scored lower. They are
// one marker's duplicate peaks only when they sit on top of each other, so the
// second candidate is kept only at least sameAgentDistance away. Unlabelled
// candidates are exempt: they share no agent to be capped on, and capping
// them would delete the markers whose label the margin check just refused.
func (d *ClassicalDetector) limitCandidates(in []Candidate) []Candidate {
	if len(in) == 0 {
		return nil
	}
	byPair := make(map[string][]int, len(in))
	var unlabelled []int
	for i, c := range in {
		if c.Agent == "" {
			unlabelled = append(unlabelled, i)
			continue
		}
		key := c.Role + "\x00" + c.Agent
		byPair[key] = append(byPair[key], i)
	}
	kept := make([]Candidate, 0, len(in))
	for _, indices := range byPair {
		best := indices[0]
		for _, i := range indices[1:] {
			if betterCandidate(in[i], in[best], i, best) {
				best = i
			}
		}
		kept = append(kept, in[best])
		second := -1
		for _, i := range indices {
			if i == best {
				continue
			}
			if math.Hypot(in[i].PX-in[best].PX, in[i].PY-in[best].PY) < d.sameAgentDistance {
				continue
			}
			if second < 0 || betterCandidate(in[i], in[second], i, second) {
				second = i
			}
		}
		if second >= 0 {
			kept = append(kept, in[second])
		}
	}
	sort.SliceStable(unlabelled, func(a, b int) bool {
		return betterCandidate(in[unlabelled[a]], in[unlabelled[b]], unlabelled[a], unlabelled[b])
	})
	keptUnlabelled := make([]Candidate, 0, len(unlabelled))
	for _, i := range unlabelled {
		blocked := false
		for _, k := range keptUnlabelled {
			if math.Hypot(in[i].PX-k.PX, in[i].PY-k.PY) < d.sameAgentDistance {
				blocked = true
				break
			}
		}
		if !blocked {
			keptUnlabelled = append(keptUnlabelled, in[i])
		}
	}
	kept = append(kept, keptUnlabelled...)
	roleFirst(kept)

	// Two candidates per pair means an attack-first truncation can fill the
	// whole budget and erase the defense team, so each role is capped first
	// and the remaining slots are filled from whichever role has more.
	attackCap := (d.maxCandidates + 1) / 2
	defenseCap := d.maxCandidates / 2
	var attack, defense []Candidate
	for _, c := range kept {
		if c.Role == RoleDefense {
			defense = append(defense, c)
		} else {
			attack = append(attack, c)
		}
	}
	attackKept := min(len(attack), attackCap)
	defenseKept := min(len(defense), defenseCap)
	selected := make([]Candidate, 0, d.maxCandidates)
	selected = append(selected, attack[:attackKept]...)
	selected = append(selected, defense[:defenseKept]...)
	if len(selected) < d.maxCandidates {
		rest := make([]Candidate, 0, len(attack)-attackKept+len(defense)-defenseKept)
		rest = append(rest, attack[attackKept:]...)
		rest = append(rest, defense[defenseKept:]...)
		roleFirst(rest)
		if room := d.maxCandidates - len(selected); len(rest) > room {
			rest = rest[:room]
		}
		selected = append(selected, rest...)
		roleFirst(selected)
	}
	return selected
}

// betterCandidate reports whether candidate a should beat b for the same
// (role, agent) pair. The detector's plausibility decides, and the earlier
// candidate breaks a tie so the result never depends on map iteration order.
func betterCandidate(a, b Candidate, ia, ib int) bool {
	sa, sb := candidatePlausibility(a), candidatePlausibility(b)
	if sa != sb {
		return sa > sb
	}
	return ia < ib
}

// roleFirst sorts candidates into Detect's output order: attack before defense,
// then score-descending, with deterministic tie-breaks.
func roleFirst(cands []Candidate) {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Role != cands[j].Role {
			return cands[i].Role == RoleAttack
		}
		si, sj := candidatePlausibility(cands[i]), candidatePlausibility(cands[j])
		if si != sj {
			return si > sj
		}
		if cands[i].Agent != cands[j].Agent {
			return cands[i].Agent < cands[j].Agent
		}
		if cands[i].PY != cands[j].PY {
			return cands[i].PY < cands[j].PY
		}
		return cands[i].PX < cands[j].PX
	})
}

// candidatePlausibility is the detector's own score: the best face NCC plus a
// capped team-ring bonus. It ranks candidates for the cap and for choosing the
// best candidate of a (role, agent) pair.
func candidatePlausibility(c Candidate) float64 {
	return c.AgentScore + ringBonusWeight*math.Min(c.RingScore, ringBonusCap)
}

type peak struct {
	x, y  int
	score float32
}

// extractRole mirrors v2t's _extract_role_candidates for one team.
func (d *ClassicalDetector) extractRole(
	role string,
	targets []string,
	faceMaps map[string]*floatImage,
	ringTeam, ringOther, ringWhite []float32,
	baseValid []bool,
	teamMaskF []float32,
	coneEnergy []float32,
	img *rgbImage,
	originX, originY int,
) []Candidate {
	n := img.w * img.h
	score := make([]float32, n)
	ringEff := make([]float32, n)
	var raw []peak

	for _, slug := range targets {
		fmap := faceMaps[slug]
		if fmap == nil {
			continue
		}
		for i := range score {
			score[i] = -9
			ringEff[i] = ringTeam[i]
		}
		spectated := d.specRole == role && d.specAgent == slug
		for i := 0; i < n; i++ {
			if !baseValid[i] {
				continue
			}
			re := ringTeam[i]
			valid := false
			if spectated {
				whiteOK := ringWhite[i] > minWhiteRing && ringWhite[i] >= ringOther[i]
				if whiteOK {
					re = float32(math.Max(float64(ringTeam[i]), 0.9*float64(ringWhite[i])))
				}
				valid = ringTeam[i] > minSpectatedRing || whiteOK
			} else {
				valid = ringTeam[i] > minRingScore
			}
			ringEff[i] = re
			if !valid {
				continue
			}
			fm := fmap.px[i]
			if math.IsNaN(float64(fm)) {
				continue
			}
			bonus := math.Min(float64(re), ringBonusCap)
			score[i] = float32(float64(fm) + ringBonusWeight*bonus)
		}

		localMax := maxFilter(score, img.w, img.h, d.nmsRadius)
		var peaks []peak
		for i := 0; i < n; i++ {
			if score[i] != localMax[i] || score[i] <= -1 {
				continue
			}
			fm := fmap.px[i]
			if math.IsNaN(float64(fm)) || float64(fm) < MinFaceScore {
				continue
			}
			if float64(fm) < StrongFaceScore && float64(ringEff[i]) < minRingWithFace {
				continue
			}
			peaks = append(peaks, peak{x: i % img.w, y: i / img.w, score: score[i]})
		}
		sort.SliceStable(peaks, func(a, b int) bool {
			if peaks[a].score != peaks[b].score {
				return peaks[a].score > peaks[b].score
			}
			if peaks[a].y != peaks[b].y {
				return peaks[a].y < peaks[b].y
			}
			return peaks[a].x < peaks[b].x
		})
		var kept []peak
		for _, p := range peaks {
			blocked := false
			for _, k := range kept {
				if math.Hypot(float64(p.x-k.x), float64(p.y-k.y)) < float64(d.nmsDist) {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			kept = append(kept, p)
			if len(kept) >= maxPeaksPerAgent {
				break
			}
		}
		raw = append(raw, kept...)
	}
	if len(raw) == 0 {
		return nil
	}

	sort.SliceStable(raw, func(a, b int) bool {
		if raw[a].score != raw[b].score {
			return raw[a].score > raw[b].score
		}
		if raw[a].y != raw[b].y {
			return raw[a].y < raw[b].y
		}
		return raw[a].x < raw[b].x
	})
	var merged []peak
	for _, p := range raw {
		blocked := false
		for _, m := range merged {
			if math.Hypot(float64(p.x-m.x), float64(p.y-m.y)) <= d.mergeDist {
				blocked = true
				break
			}
		}
		if !blocked {
			merged = append(merged, p)
		}
	}

	out := make([]Candidate, 0, len(merged))
	for _, p := range merged {
		scores := make([]agentScore, 0, len(targets))
		for _, slug := range targets {
			fmap := faceMaps[slug]
			if fmap == nil {
				continue
			}
			scores = append(scores, agentScore{
				slug:  slug,
				score: faceScoreAt(fmap, d.variants[slug], img, p.x, p.y),
			})
		}
		bestAgent, bestScore := decideAgent(scores, agentMargin)
		rScore := max3x3(ringTeam, p.x, p.y, img.w, img.h)
		wScore := max3x3(ringWhite, p.x, p.y, img.w, img.h)
		dx, dy, conf := d.view.estimate(p.x, p.y, coneEnergy, teamMaskF, img.w, img.h)
		out = append(out, Candidate{
			PX:             float64(originX + p.x),
			PY:             float64(originY + p.y),
			Role:           role,
			RingScore:      rScore,
			WhiteRingScore: wScore,
			AgentScore:     bestScore,
			Agent:          bestAgent,
			AgentScores:    agentScoreMap(scores),
			ViewDX:         dx,
			ViewDY:         dy,
			ViewConf:       conf,
		})
	}
	return out
}

// max3x3 returns the maximum of the in-bounds 3x3 neighbourhood.
func max3x3(src []float32, x, y, w, h int) float64 {
	best := -math.MaxFloat64
	for yy := y - 1; yy <= y+1; yy++ {
		if yy < 0 || yy >= h {
			continue
		}
		for xx := x - 1; xx <= x+1; xx++ {
			if xx < 0 || xx >= w {
				continue
			}
			if v := float64(src[yy*w+xx]); v > best {
				best = v
			}
		}
	}
	if best == -math.MaxFloat64 {
		return 0
	}
	return best
}

type viewCone struct {
	viewRad   int
	coneMask  []bool
	tipMask   []bool
	coneBins  []int
	tipBins   []int
	binAngles [72]float64
}

// newViewCone builds the view-cone bins: 72 bins over a radius-25*scale patch.
func newViewCone(scale float64) *viewCone {
	v := &viewCone{}
	v.viewRad = int(math.Ceil(25 * scale))
	grid := 2*v.viewRad + 1
	v.coneMask = make([]bool, grid*grid)
	v.tipMask = make([]bool, grid*grid)
	v.coneBins = make([]int, grid*grid)
	v.tipBins = make([]int, grid*grid)
	for y := 0; y < grid; y++ {
		vy := float64(y - v.viewRad)
		for x := 0; x < grid; x++ {
			vx := float64(x - v.viewRad)
			dist := math.Hypot(vx, vy)
			i := y*grid + x
			v.coneMask[i] = dist >= 10.5*scale && dist <= 24.5*scale
			v.tipMask[i] = dist >= 7.0*scale && dist <= 12.5*scale
			bin := int((math.Atan2(vy, vx)+math.Pi)/(2*math.Pi)*72) % 72
			if bin < 0 {
				bin += 72
			}
			v.coneBins[i] = bin
			v.tipBins[i] = bin
		}
	}
	for i := 0; i < 72; i++ {
		v.binAngles[i] = -math.Pi + (float64(i)+0.5)*(2*math.Pi/72)
	}
	return v
}

// estimate mirrors v2t's _estimate_view_dir: 72-bin cone/tip histograms,
// circular Hanning smoothing, and a weighted direction vector.
func (v *viewCone) estimate(cx, cy int, coneEnergy, teamMask []float32, w, h int) (float64, float64, float64) {
	vr := v.viewRad
	if cx-vr < 0 || cy-vr < 0 || cx+vr >= w || cy+vr >= h {
		return 1, 0, 0
	}
	grid := 2*vr + 1
	var coneHist, tipHist [72]float64
	for gy := 0; gy < grid; gy++ {
		row := (cy-vr+gy)*w + cx - vr
		for gx := 0; gx < grid; gx++ {
			i := gy*grid + gx
			if v.coneMask[i] {
				coneHist[v.coneBins[i]] += float64(coneEnergy[row+gx])
			}
			if v.tipMask[i] {
				tipHist[v.tipBins[i]] += float64(teamMask[row+gx])
			}
		}
	}
	coneSm := circularSmooth(coneHist[:], 5)
	tipSm := circularSmooth(tipHist[:], 2)

	cMax := maxSlice(coneSm)
	tMax := maxSlice(tipSm)
	var comb [72]float64
	for i := 0; i < 72; i++ {
		cNorm := 0.0
		if cMax > 1e-5 {
			cNorm = coneSm[i] / cMax
		}
		tNorm := 0.0
		if tMax > 1e-5 {
			tNorm = tipSm[i] / tMax
		}
		comb[i] = 0.5*cNorm + tNorm
	}
	peak := 0
	for i := 1; i < 72; i++ {
		if comb[i] > comb[peak] {
			peak = i
		}
	}
	conf := cMax/30.0 + 0.5*float64(b2i(tMax > 1))
	if conf > 1 {
		conf = 1
	}
	var vx, vy float64
	for delta := -3; delta <= 3; delta++ {
		idx := (peak + delta + 72) % 72
		weight := math.Max(0, comb[idx])
		vx += weight * math.Cos(v.binAngles[idx])
		vy += weight * math.Sin(v.binAngles[idx])
	}
	norm := math.Hypot(vx, vy)
	if norm == 0 {
		norm = 1
	}
	return vx / norm, vy / norm, conf
}

type ringField struct {
	atk     []float32
	def     []float32
	white   []float32
	atkMask []float32
	defMask []float32
	atkDil  []float32
	defDil  []float32
}

// computeRingField builds the HSV ring masks and donut scores for one crop.
func computeRingField(img *rgbImage, hue, sat, val []uint8, playable []bool, rIn, rOut, centerR float64) *ringField {
	w, h := img.w, img.h
	n := w * h
	red := make([]bool, n)
	teal := make([]bool, n)
	white := make([]bool, n)
	for i := 0; i < n; i++ {
		hh, ss, vv := hue[i], sat[i], val[i]
		red[i] = (hh <= 16 || hh >= 158) && ss >= 50 && vv >= 75
		teal[i] = hh >= 70 && hh <= 108 && ss >= 45 && vv >= 85
		white[i] = ss <= 55 && vv >= 195
	}

	ringAtkRaw, atkMaskF := donutRing(andMask(red, playable), w, h, rIn, rOut, centerR)
	ringDefRaw, defMaskF := donutRing(andMask(teal, playable), w, h, rIn, rOut, centerR)
	ringWhite, _ := donutRing(andMask(white, playable), w, h, rIn, rOut, centerR)

	// Suppress cross-team ring bleed in a local 7x7 ellipse.
	atkDil := crossDilate(ringAtkRaw, w, h)
	defDil := crossDilate(ringDefRaw, w, h)
	ringAtk := make([]float32, n)
	ringDef := make([]float32, n)
	for i := 0; i < n; i++ {
		if ringAtkRaw[i] > defDil[i] {
			ringAtk[i] = ringAtkRaw[i]
		}
		if ringDefRaw[i] > atkDil[i] {
			ringDef[i] = ringDefRaw[i]
		}
	}
	return &ringField{
		atk:     ringAtk,
		def:     ringDef,
		white:   ringWhite,
		atkMask: atkMaskF,
		defMask: defMaskF,
		atkDil:  atkDil,
		defDil:  defDil,
	}
}

// circularSmooth is np.convolve(..., mode="valid") with a Hanning kernel.
func circularSmooth(arr []float64, radius int) []float64 {
	if radius <= 0 {
		out := make([]float64, len(arr))
		copy(out, arr)
		return out
	}
	kLen := 2*radius + 1
	ker := make([]float64, kLen)
	var sum float64
	for i := 1; i <= kLen; i++ {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(kLen+1))
		ker[i-1] = w
		sum += w
	}
	for i := range ker {
		ker[i] /= sum
	}
	out := make([]float64, len(arr))
	n := len(arr)
	for i := 0; i < n; i++ {
		var v float64
		for j, kw := range ker {
			idx := ((i+j-radius)%n + n) % n
			v += kw * arr[idx]
		}
		out[i] = v
	}
	return out
}

// suppressCrossTeamBleed rejects weak candidates sitting on a strong opposing
// icon, mirroring v2t's _suppress_cross_team_bleed.
func suppressCrossTeamBleed(cands, other []Candidate, scale float64) []Candidate {
	closeR := 7.5 * scale
	bleedR := 10.5 * scale
	var strong []Candidate
	for _, o := range other {
		if o.RingScore >= 0.16 && o.AgentScore >= 0.42 {
			strong = append(strong, o)
		}
	}
	if len(strong) == 0 {
		return cands
	}
	kept := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		blocked := false
		for _, o := range strong {
			dist := math.Hypot(c.PX-o.PX, c.PY-o.PY)
			if dist <= closeR && o.AgentScore-c.AgentScore >= 0.10 {
				blocked = true
				break
			}
			if dist <= bleedR && o.RingScore >= 0.30 && c.RingScore < 0.28 && c.RingScore < 0.45*o.RingScore {
				blocked = true
				break
			}
		}
		if !blocked {
			kept = append(kept, c)
		}
	}
	return kept
}

// alphaMask01 thresholds the alpha channel at v2t's alpha > 15 cutoff and
// returns a 0/1 mask.
func alphaMask01(img image.Image) *floatImage {
	b := img.Bounds()
	out := newFloatImage(b.Dx(), b.Dy(), 0)
	if src, ok := img.(*image.NRGBA); ok {
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				if src.Pix[src.PixOffset(b.Min.X+x, b.Min.Y+y)+3] > 15 {
					out.px[y*out.w+x] = 1
				}
			}
		}
		return out
	}
	for y := 0; y < out.h; y++ {
		for x := 0; x < out.w; x++ {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a>>8 > 15 {
				out.px[y*out.w+x] = 1
			}
		}
	}
	return out
}

func andMask(mask, keep []bool) []bool {
	out := make([]bool, len(mask))
	for i := range mask {
		out[i] = mask[i] && keep[i]
	}
	return out
}

func sortedUnique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func unionSorted(a, b []string) []string {
	all := make([]string, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return sortedUnique(all)
}

func maxSlice(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
