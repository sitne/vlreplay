package vodanalyze

import (
	"math"
	"sort"
	"strings"
)

// UtilityObs represents a single-frame minimap utility observation.
type UtilityObs struct {
	TMs       int64
	U, V      float64 // 0..1 normalized map coordinates
	EndU      float64 // optional 2nd endpoint for walls
	EndV      float64
	RadiusUV  float64
	Kind      string // smoke|wall|scan|deployable|possessable|icon
	Slug      string
	Team      string
	AgentHint string
	Conf      float64
}

// ClusteredUtility represents a multi-frame spatiotemporally clustered utility event.
type ClusteredUtility struct {
	StartMs, EndMs int64
	U, V           float64
	EndU, EndV     float64
	RadiusUV       float64
	Kind           string
	Slug           string
	Team           string
	AgentHint      string
	MeanConf       float64
	ObsCount       int
}

// UtilityLifetimeRule defines temporal and spatial clustering parameters for a utility kind.
type UtilityLifetimeRule struct {
	MinMs           int64
	MaxMs           int64
	MergeGapMs      int64
	SpatialRadiusUV float64
}

const (
	utilKindSmoke       = "smoke"
	utilKindWall        = "wall"
	utilKindScan        = "scan"
	utilKindDeployable  = "deployable"
	utilKindPossessable = "possessable"
	utilKindIcon        = "icon"

	utilSingleFrameHighConf = 0.65
	utilMinObsWeight        = 0.01
)

var utilityLifetimeRules = map[string]UtilityLifetimeRule{
	utilKindSmoke: {
		MinMs:           4000,
		MaxMs:           25000,
		MergeGapMs:      3500,
		SpatialRadiusUV: 0.045,
	},
	utilKindWall: {
		MinMs:           2000,
		MaxMs:           42000,
		MergeGapMs:      3000,
		SpatialRadiusUV: 0.06,
	},
	utilKindScan: {
		MinMs:           500,
		MaxMs:           10000,
		MergeGapMs:      2000,
		SpatialRadiusUV: 0.05,
	},
	utilKindDeployable: {
		MinMs:           2000,
		MaxMs:           110000,
		MergeGapMs:      4000,
		SpatialRadiusUV: 0.035,
	},
	utilKindPossessable: {
		MinMs:           500,
		MaxMs:           15000,
		MergeGapMs:      1500,
		SpatialRadiusUV: 0.12,
	},
	utilKindIcon: {
		MinMs:           500,
		MaxMs:           20000,
		MergeGapMs:      2000,
		SpatialRadiusUV: 0.05,
	},
}

// LookupUtilityLifetimeRule returns the clustering/lifetime rule for a utility kind.
// Unknown kinds fall back to the icon rule.
func LookupUtilityLifetimeRule(kind string) UtilityLifetimeRule {
	if r, ok := utilityLifetimeRules[normalizeUtilKind(kind)]; ok {
		return r
	}
	return utilityLifetimeRules[utilKindIcon]
}

func normalizeUtilKind(kind string) string {
	return strings.ToLower(strings.TrimSpace(kind))
}

type activeUtilCluster struct {
	kind    string
	startMs int64
	endMs   int64

	wSum    float64
	uSum    float64
	vSum    float64
	endWSum float64
	endUSum float64
	endVSum float64
	radWSum float64
	radSum  float64

	firstU float64
	firstV float64
	lastU  float64
	lastV  float64

	confSum  float64
	obsCount int

	slugVotes  map[string]float64
	teamVotes  map[string]float64
	agentVotes map[string]float64
}

func newActiveUtilCluster(kind string, o UtilityObs, w float64) *activeUtilCluster {
	cl := &activeUtilCluster{
		kind:       kind,
		startMs:    o.TMs,
		endMs:      o.TMs,
		wSum:       w,
		uSum:       o.U * w,
		vSum:       o.V * w,
		firstU:     o.U,
		firstV:     o.V,
		lastU:      o.U,
		lastV:      o.V,
		confSum:    o.Conf,
		obsCount:   1,
		slugVotes:  make(map[string]float64),
		teamVotes:  make(map[string]float64),
		agentVotes: make(map[string]float64),
	}
	if hasWallEndpoint(o.EndU, o.EndV) {
		cl.endWSum = w
		cl.endUSum = o.EndU * w
		cl.endVSum = o.EndV * w
	}
	if o.RadiusUV > 0 {
		cl.radWSum = w
		cl.radSum = o.RadiusUV * w
	}
	addVote(cl.slugVotes, o.Slug, w)
	addVote(cl.teamVotes, o.Team, w)
	addVote(cl.agentVotes, o.AgentHint, w)
	return cl
}

func (cl *activeUtilCluster) u() float64 {
	if cl.wSum <= 0 {
		return 0
	}
	return cl.uSum / cl.wSum
}

func (cl *activeUtilCluster) v() float64 {
	if cl.wSum <= 0 {
		return 0
	}
	return cl.vSum / cl.wSum
}

func (cl *activeUtilCluster) hasEnd() bool {
	return cl.endWSum > 0
}

func (cl *activeUtilCluster) endU() float64 {
	if cl.endWSum <= 0 {
		return 0
	}
	return cl.endUSum / cl.endWSum
}

func (cl *activeUtilCluster) endV() float64 {
	if cl.endWSum <= 0 {
		return 0
	}
	return cl.endVSum / cl.endWSum
}

func (cl *activeUtilCluster) radiusUV() float64 {
	if cl.radWSum <= 0 {
		return 0
	}
	return cl.radSum / cl.radWSum
}

func (cl *activeUtilCluster) addObs(o UtilityObs, w float64, swapWallEnds bool) {
	u, v := o.U, o.V
	eu, ev := o.EndU, o.EndV
	if swapWallEnds && hasWallEndpoint(eu, ev) {
		u, v, eu, ev = eu, ev, u, v
	}

	if o.TMs < cl.startMs {
		cl.startMs = o.TMs
		cl.firstU = u
		cl.firstV = v
	}
	if o.TMs >= cl.endMs {
		cl.endMs = o.TMs
		cl.lastU = u
		cl.lastV = v
	}

	cl.wSum += w
	cl.uSum += u * w
	cl.vSum += v * w
	if hasWallEndpoint(eu, ev) {
		cl.endWSum += w
		cl.endUSum += eu * w
		cl.endVSum += ev * w
	}
	if o.RadiusUV > 0 {
		cl.radWSum += w
		cl.radSum += o.RadiusUV * w
	}
	cl.confSum += o.Conf
	cl.obsCount++
	addVote(cl.slugVotes, o.Slug, w)
	addVote(cl.teamVotes, o.Team, w)
	addVote(cl.agentVotes, o.AgentHint, w)
}

func (cl *activeUtilCluster) mergeFrom(other *activeUtilCluster, swapWallEnds bool) {
	if other.startMs < cl.startMs {
		cl.startMs = other.startMs
		cl.firstU = other.firstU
		cl.firstV = other.firstV
	}
	if other.endMs >= cl.endMs {
		cl.endMs = other.endMs
		cl.lastU = other.lastU
		cl.lastV = other.lastV
	}

	if swapWallEnds && cl.hasEnd() && other.hasEnd() {
		cl.wSum += other.endWSum
		cl.uSum += other.endUSum
		cl.vSum += other.endVSum
		cl.endWSum += other.wSum
		cl.endUSum += other.uSum
		cl.endVSum += other.vSum
	} else {
		cl.wSum += other.wSum
		cl.uSum += other.uSum
		cl.vSum += other.vSum
		cl.endWSum += other.endWSum
		cl.endUSum += other.endUSum
		cl.endVSum += other.endVSum
	}

	cl.radWSum += other.radWSum
	cl.radSum += other.radSum
	cl.confSum += other.confSum
	cl.obsCount += other.obsCount

	mergeVotes(cl.slugVotes, other.slugVotes)
	mergeVotes(cl.teamVotes, other.teamVotes)
	mergeVotes(cl.agentVotes, other.agentVotes)
}

// ClusterUtilities groups single-frame minimap utility observations into
// spatiotemporally consistent utility events, merges fragmented tracks, and
// filters out single-frame noise and out-of-range lifetimes.
func ClusterUtilities(obs []UtilityObs) []ClusteredUtility {
	if len(obs) == 0 {
		return nil
	}

	sorted := make([]UtilityObs, len(obs))
	copy(sorted, obs)
	for i := range sorted {
		sorted[i].Kind = normalizeUtilKind(sorted[i].Kind)
		if sorted[i].TMs < 0 {
			sorted[i].TMs = 0
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].TMs < sorted[j].TMs
	})

	// Pass 1: Associate observations to active clusters by kind + spatial proximity + gap tolerance.
	var clusters []*activeUtilCluster
	for _, o := range sorted {
		rule := LookupUtilityLifetimeRule(o.Kind)
		w := obsWeight(o.Conf)

		var best *activeUtilCluster
		bestDist := math.Inf(1)
		bestSwap := false

		for _, cl := range clusters {
			if cl.kind != o.Kind {
				continue
			}
			gap := o.TMs - cl.endMs
			if gap < 0 || gap > rule.MergeGapMs {
				continue
			}
			dist, swap := obsClusterDistance(cl, o)
			if dist <= rule.SpatialRadiusUV && dist < bestDist {
				best = cl
				bestDist = dist
				bestSwap = swap
			}
		}

		if best != nil {
			best.addObs(o, w, bestSwap)
			continue
		}
		clusters = append(clusters, newActiveUtilCluster(o.Kind, o, w))
	}

	// Pass 2: Merge fragmented clusters of the same kind within gap and spatial radius.
	clusters = mergeUtilityFragments(clusters)

	// Pass 3: Filter noise and out-of-range lifetimes, then build consensus output.
	out := make([]ClusteredUtility, 0, len(clusters))
	for _, cl := range clusters {
		if cl.obsCount <= 0 {
			continue
		}
		rule := LookupUtilityLifetimeRule(cl.kind)
		meanConf := cl.confSum / float64(cl.obsCount)

		if cl.obsCount < 2 {
			if !((cl.kind == utilKindScan || cl.kind == utilKindPossessable) && meanConf >= utilSingleFrameHighConf) {
				continue
			}
		} else {
			durMs := cl.endMs - cl.startMs
			if durMs < rule.MinMs || durMs > rule.MaxMs {
				continue
			}
		}

		out = append(out, ClusteredUtility{
			StartMs:   cl.startMs,
			EndMs:     cl.endMs,
			U:         cl.u(),
			V:         cl.v(),
			EndU:      cl.endU(),
			EndV:      cl.endV(),
			RadiusUV:  cl.radiusUV(),
			Kind:      cl.kind,
			Slug:      topVote(cl.slugVotes),
			Team:      topVote(cl.teamVotes),
			AgentHint: topVote(cl.agentVotes),
			MeanConf:  meanConf,
			ObsCount:  cl.obsCount,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].StartMs != out[j].StartMs {
			return out[i].StartMs < out[j].StartMs
		}
		if out[i].EndMs != out[j].EndMs {
			return out[i].EndMs < out[j].EndMs
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].U != out[j].U {
			return out[i].U < out[j].U
		}
		return out[i].V < out[j].V
	})

	return out
}

func mergeUtilityFragments(clusters []*activeUtilCluster) []*activeUtilCluster {
	if len(clusters) < 2 {
		return clusters
	}
	sort.SliceStable(clusters, func(i, j int) bool {
		if clusters[i].startMs != clusters[j].startMs {
			return clusters[i].startMs < clusters[j].startMs
		}
		return clusters[i].endMs < clusters[j].endMs
	})

	out := make([]*activeUtilCluster, 0, len(clusters))
	for _, cl := range clusters {
		rule := LookupUtilityLifetimeRule(cl.kind)
		var best *activeUtilCluster
		bestDist := math.Inf(1)
		bestSwap := false

		for _, dst := range out {
			if dst.kind != cl.kind {
				continue
			}
			gap := cl.startMs - dst.endMs
			if gap < 0 || gap > rule.MergeGapMs {
				continue
			}
			dist, swap := clusterPairDistance(dst, cl)
			if dist <= rule.SpatialRadiusUV && dist < bestDist {
				best = dst
				bestDist = dist
				bestSwap = swap
			}
		}

		if best != nil {
			best.mergeFrom(cl, bestSwap)
			continue
		}
		out = append(out, cl)
	}
	return out
}

func obsClusterDistance(cl *activeUtilCluster, o UtilityObs) (float64, bool) {
	switch cl.kind {
	case utilKindPossessable:
		return math.Hypot(o.U-cl.lastU, o.V-cl.lastV), false
	case utilKindWall:
		if cl.hasEnd() && hasWallEndpoint(o.EndU, o.EndV) {
			return wallEndpointDistance(cl.u(), cl.v(), cl.endU(), cl.endV(), o.U, o.V, o.EndU, o.EndV)
		}
	}
	return math.Hypot(o.U-cl.u(), o.V-cl.v()), false
}

func clusterPairDistance(earlier, later *activeUtilCluster) (float64, bool) {
	switch earlier.kind {
	case utilKindPossessable:
		return math.Hypot(later.firstU-earlier.lastU, later.firstV-earlier.lastV), false
	case utilKindWall:
		if earlier.hasEnd() && later.hasEnd() {
			return wallEndpointDistance(
				earlier.u(), earlier.v(), earlier.endU(), earlier.endV(),
				later.u(), later.v(), later.endU(), later.endV(),
			)
		}
	}
	return math.Hypot(later.u()-earlier.u(), later.v()-earlier.v()), false
}

func wallEndpointDistance(au, av, aeu, aev, bu, bv, beu, bev float64) (float64, bool) {
	dDirect := math.Max(math.Hypot(bu-au, bv-av), math.Hypot(beu-aeu, bev-aev))
	dSwap := math.Max(math.Hypot(beu-au, bev-av), math.Hypot(bu-aeu, bv-aev))
	if dSwap < dDirect {
		return dSwap, true
	}
	return dDirect, false
}

func hasWallEndpoint(endU, endV float64) bool {
	return endU != 0 || endV != 0
}

func obsWeight(conf float64) float64 {
	if conf < utilMinObsWeight || math.IsNaN(conf) || math.IsInf(conf, 0) {
		return utilMinObsWeight
	}
	return conf
}

func addVote(votes map[string]float64, val string, w float64) {
	if val == "" {
		return
	}
	votes[val] += w
}

func mergeVotes(dst, src map[string]float64) {
	for k, v := range src {
		dst[k] += v
	}
}

func topVote(votes map[string]float64) string {
	bestKey := ""
	bestVal := -1.0
	for k, v := range votes {
		if v > bestVal || (v == bestVal && (bestKey == "" || k < bestKey)) {
			bestKey = k
			bestVal = v
		}
	}
	return bestKey
}
