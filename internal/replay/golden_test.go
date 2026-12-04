package replay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// goldenReplayFile is a real v2t match with plants, three rounds and enough
// utility to exercise the whole state pipeline. The golden expectations below
// were captured from it; the test skips where the sibling v2t workspace is not
// checked out.
const goldenReplayFile = "a8f900110197.json"

// goldenFrame is the compact, stable projection of a FrameState the golden test
// pins: counts and per-player scalars that any future change to the adapter or
// the state computation would move.
type goldenFrame struct {
	TMs           int64          `json:"tMs"`
	Round         int            `json:"round"`
	Phase         string         `json:"phase"`
	Clock         string         `json:"clock"`
	ScoreDefender int            `json:"scoreDefender"`
	ScoreAttacker int            `json:"scoreAttacker"`
	Players       []goldenPlayer `json:"players"`
	Abilities     int            `json:"activeAbilities"`
	Volumes       int            `json:"activeGroundVolumes"`
	Doors         int            `json:"activeDoors"`
	Shots         int            `json:"recentShots"`
	Kills         int            `json:"recentKills"`
	Deaths        int            `json:"roundDeaths"`
	Spike         goldenSpike    `json:"spike"`
}

type goldenPlayer struct {
	Slot     int     `json:"slot"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Valid    bool    `json:"valid"`
	Hp       int     `json:"hp"`
	Shield   int     `json:"shield"`
	Overheal int     `json:"overheal"`
	Alive    bool    `json:"alive"`
	Weapon   string  `json:"weapon"`
	Mag      *int    `json:"mag"`
	Money    int     `json:"money"`
	Kills    int     `json:"kills"`
	Deaths   int     `json:"deaths"`
	Assists  int     `json:"assists"`
	HasSpike bool    `json:"hasSpike"`
}

type goldenSpike struct {
	Status      string   `json:"status"`
	CarrierSlot *int     `json:"carrierSlot"`
	Site        *string  `json:"site"`
	PlantMs     *int64   `json:"plantMs"`
	Remaining   *float64 `json:"remainingSec"`
}

// projectFrame reduces a FrameState to the golden projection.
func projectFrame(frame *FrameState) goldenFrame {
	out := goldenFrame{
		TMs:           frame.TMs,
		Round:         frame.Round.Index,
		Phase:         string(frame.RoundPhase),
		Clock:         frame.ClockText,
		ScoreDefender: frame.ScoreDefender,
		ScoreAttacker: frame.ScoreAttacker,
		Abilities:     len(frame.ActiveAbilities),
		Volumes:       len(frame.ActiveGroundVolumes),
		Doors:         len(frame.ActiveDoors),
		Shots:         len(frame.RecentShots),
		Kills:         len(frame.RecentKills),
		Deaths:        len(frame.RoundDeaths),
		Spike: goldenSpike{
			Status:      frame.Spike.Status,
			CarrierSlot: frame.Spike.CarrierSlot,
			Site:        frame.Spike.Site,
			PlantMs:     frame.Spike.PlantMs,
			Remaining:   frame.Spike.TimeRemainingSec,
		},
	}
	for _, player := range frame.Players {
		out.Players = append(out.Players, goldenPlayer{
			Slot:     player.Player.Slot,
			X:        player.Pose.X,
			Y:        player.Pose.Y,
			Valid:    player.Pose.Valid,
			Hp:       player.Hp,
			Shield:   player.Shield,
			Overheal: player.Overheal,
			Alive:    player.Alive,
			Weapon:   player.Weapon,
			Mag:      player.MagAmmo,
			Money:    player.Money,
			Kills:    player.Kills,
			Deaths:   player.Deaths,
			Assists:  player.Assists,
			HasSpike: player.HasSpike,
		})
	}
	return out
}

// goldenFrames loads the golden replay and projects the frame state at six
// moments: the first buy phase, the first kill, a live moment, just after a
// plant, the middle of the last round and its end. Between them they cover the
// buy/live/planted phases, a recent kill and death marker, ability and utility
// counts and the spike states.
func goldenFrames(t *testing.T) []goldenFrame {
	t.Helper()
	dir := v2tMatchesDir(t)
	path := filepath.Join(dir, goldenReplayFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no %s in %s", goldenReplayFile, dir)
	}
	bundle, err := LoadV2TReplay("a8f900110197", raw, "v2t", nil)
	if err != nil {
		t.Fatalf("LoadV2TReplay(%s): %v", path, err)
	}
	if len(bundle.Rounds) < 3 {
		t.Fatalf("rounds = %d, want at least 3", len(bundle.Rounds))
	}
	first := bundle.Rounds[0]
	last := bundle.Rounds[len(bundle.Rounds)-1]

	// The first kill's frame shows the recent-kill feed, the scoreboard counts,
	// the hp snapshot and the round's death marker.
	if len(bundle.Kills) == 0 {
		t.Fatal("the golden replay has no kills, so the golden times are stale")
	}
	times := []int64{
		first.ResetMs + 5000,
		bundle.Kills[0].T + 100,
	}
	planted := -1
	for i := range bundle.Rounds {
		if bundle.Rounds[i].PlantMs != nil {
			planted = i
			break
		}
	}
	if planted < 0 {
		t.Fatal("the golden replay has no plant, so the golden times are stale")
	}
	times = append(times,
		first.BuyEndMs+40_000,
		*bundle.Rounds[planted].PlantMs+20_000,
		last.ResetMs+(last.EndMs-last.ResetMs)/2,
		last.EndMs-1,
	)

	frames := make([]goldenFrame, 0, len(times))
	for _, tMs := range times {
		state := bundle.FrameStateAt(tMs)
		if state == nil {
			t.Fatalf("nil frame state at %d ms", tMs)
		}
		frames = append(frames, projectFrame(state))
	}
	return frames
}

// goldenWant is the captured projection of the golden replay. Regenerate it
// only when an intended behaviour change moves the numbers, and explain why in
// the commit.
const goldenWant = `[{"tMs":5000,"round":0,"phase":"buy","clock":"0:24","scoreDefender":0,"scoreAttacker":0,"players":[{"slot":0,"x":9389.229,"y":9809.754,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":1,"x":10063.928,"y":396.099,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":2,"x":7590.033,"y":3512.565,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":3,"x":8971.559,"y":9552.726,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":4,"x":10192.442,"y":9777.625,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":5,"x":5276.78,"y":2677.224,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":6,"x":4859.109,"y":2934.252,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":7,"x":5276.78,"y":3191.28,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":8,"x":4634.209,"y":3608.951,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":9,"x":0,"y":0,"valid":false,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":800,"kills":0,"deaths":0,"assists":0,"hasSpike":false}],"activeAbilities":0,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":0,"roundDeaths":0,"spike":{"status":"dropped","carrierSlot":null,"site":null,"plantMs":90100,"remainingSec":null}},{"tMs":66700,"round":0,"phase":"live","clock":"1:02","scoreDefender":0,"scoreAttacker":0,"players":[{"slot":0,"x":10966.7398,"y":5035.4564,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":1,"x":10157.1011,"y":302.9268,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":1300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":2,"x":8714.531,"y":2805.738,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Classic","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":3,"x":11275.1734,"y":5713.3682,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Marshal","mag":null,"money":1200,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":4,"x":10545.856,"y":6789.673,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1600,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":5,"x":7827.7834,"y":2577.6252,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":6,"x":7448.6675000000005,"y":3004.9347,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":200,"kills":1,"deaths":0,"assists":0,"hasSpike":false},{"slot":7,"x":7204.4905,"y":813.77,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Outlaw","mag":null,"money":50,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":8,"x":9500.0726,"y":4476.42,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":2000,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":9,"x":8328.988,"y":8620.999,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Bulldog","mag":null,"money":50,"kills":0,"deaths":0,"assists":0,"hasSpike":false}],"activeAbilities":1,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":1,"roundDeaths":1,"spike":{"status":"dropped","carrierSlot":null,"site":null,"plantMs":90100,"remainingSec":null}},{"tMs":68600,"round":0,"phase":"live","clock":"1:00","scoreDefender":0,"scoreAttacker":0,"players":[{"slot":0,"x":10931.398,"y":4572.806,"valid":true,"hp":22,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":1,"x":10128.185,"y":299.714,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":1300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":2,"x":8714.531,"y":2805.738,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Classic","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":3,"x":11075.976,"y":5070.798,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Marshal","mag":null,"money":1200,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":4,"x":11156.298,"y":5311.762,"valid":true,"hp":100,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1600,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":5,"x":7590.033,"y":3641.079,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":300,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":6,"x":7750.675,"y":3737.465,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":200,"kills":1,"deaths":0,"assists":0,"hasSpike":false},{"slot":7,"x":6722.563,"y":588.87,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Outlaw","mag":null,"money":50,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":8,"x":9549.872,"y":4315.778,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":2000,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":9,"x":8328.988,"y":8620.999,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Bulldog","mag":null,"money":50,"kills":0,"deaths":0,"assists":0,"hasSpike":false}],"activeAbilities":0,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":1,"roundDeaths":1,"spike":{"status":"dropped","carrierSlot":null,"site":null,"plantMs":90100,"remainingSec":null}},{"tMs":110100,"round":0,"phase":"planted","clock":"0:25","scoreDefender":0,"scoreAttacker":0,"players":[{"slot":0,"x":3445.454,"y":7898.107,"valid":true,"hp":22,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1300,"kills":1,"deaths":0,"assists":0,"hasSpike":false},{"slot":1,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Classic","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":2,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Classic","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":3,"x":8393.245,"y":7625.015,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Marshal","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":4,"x":7734.611,"y":7946.2995,"valid":true,"hp":25,"shield":0,"overheal":0,"alive":true,"weapon":"Bandit","mag":null,"money":1600,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":5,"x":7638.2255000000005,"y":12123.0065,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Classic","mag":null,"money":600,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":6,"x":7092.0405,"y":10998.509,"valid":true,"hp":86,"shield":25,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":500,"kills":2,"deaths":0,"assists":0,"hasSpike":false},{"slot":7,"x":5035.816,"y":10227.424500000001,"valid":true,"hp":99,"shield":25,"overheal":0,"alive":true,"weapon":"Outlaw","mag":null,"money":350,"kills":1,"deaths":0,"assists":0,"hasSpike":false},{"slot":8,"x":7879.189,"y":3191.28,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Bandit","mag":null,"money":0,"kills":0,"deaths":1,"assists":0,"hasSpike":false},{"slot":9,"x":5742.643,"y":8829.833999999999,"valid":true,"hp":22,"shield":50,"overheal":0,"alive":true,"weapon":"Bulldog","mag":null,"money":350,"kills":0,"deaths":0,"assists":0,"hasSpike":false}],"activeAbilities":1,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":0,"roundDeaths":4,"spike":{"status":"planted","carrierSlot":null,"site":null,"plantMs":90100,"remainingSec":25}},{"tMs":318250,"round":2,"phase":"live","clock":"0:50","scoreDefender":1,"scoreAttacker":1,"players":[{"slot":0,"x":8618.145,"y":5329.4324,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Phantom","mag":null,"money":350,"kills":3,"deaths":1,"assists":0,"hasSpike":false},{"slot":1,"x":9377.9843,"y":2863.5693,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":100,"kills":0,"deaths":2,"assists":0,"hasSpike":false},{"slot":2,"x":9435.8156,"y":1069.1913499999998,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":200,"kills":1,"deaths":2,"assists":0,"hasSpike":false},{"slot":3,"x":8618.145,"y":10645.095,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Guardian","mag":null,"money":1550,"kills":0,"deaths":2,"assists":0,"hasSpike":false},{"slot":4,"x":8393.245,"y":7528.629,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Phantom","mag":null,"money":100,"kills":1,"deaths":1,"assists":0,"hasSpike":false},{"slot":5,"x":6272.764,"y":7657.143,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Vandal","mag":null,"money":200,"kills":0,"deaths":0,"assists":0,"hasSpike":false},{"slot":6,"x":6486.4183,"y":8059.5531,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Vandal","mag":null,"money":550,"kills":2,"deaths":1,"assists":0,"hasSpike":false},{"slot":7,"x":5633.40635,"y":9279.63325,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Operator","mag":null,"money":50,"kills":1,"deaths":1,"assists":0,"hasSpike":false},{"slot":8,"x":4891.237,"y":4571.1993,"valid":true,"hp":100,"shield":25,"overheal":0,"alive":true,"weapon":"Vandal","mag":null,"money":400,"kills":1,"deaths":2,"assists":0,"hasSpike":false},{"slot":9,"x":5281.599,"y":8850.717550000001,"valid":true,"hp":100,"shield":50,"overheal":0,"alive":true,"weapon":"Vandal","mag":null,"money":600,"kills":3,"deaths":1,"assists":0,"hasSpike":false}],"activeAbilities":1,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":0,"roundDeaths":0,"spike":{"status":"dropped","carrierSlot":null,"site":null,"plantMs":363300,"remainingSec":null}},{"tMs":397299,"round":2,"phase":"planted","clock":"0:12","scoreDefender":1,"scoreAttacker":1,"players":[{"slot":0,"x":7622.161,"y":12026.621,"valid":true,"hp":34,"shield":0,"overheal":0,"alive":true,"weapon":"Phantom","mag":null,"money":350,"kills":5,"deaths":1,"assists":0,"hasSpike":false},{"slot":1,"x":7975.575,"y":11641.079,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Guardian","mag":null,"money":0,"kills":0,"deaths":3,"assists":0,"hasSpike":false},{"slot":2,"x":6818.948,"y":11223.408,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":2,"deaths":3,"assists":0,"hasSpike":false},{"slot":3,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Phantom","mag":null,"money":350,"kills":1,"deaths":3,"assists":0,"hasSpike":false},{"slot":4,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Phantom","mag":null,"money":0,"kills":2,"deaths":2,"assists":0,"hasSpike":false},{"slot":5,"x":8039.832,"y":10388.067,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":3,"deaths":1,"assists":0,"hasSpike":false},{"slot":6,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":2,"deaths":2,"assists":0,"hasSpike":false},{"slot":7,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":2,"deaths":2,"assists":0,"hasSpike":false},{"slot":8,"x":0,"y":0,"valid":false,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":1,"deaths":3,"assists":0,"hasSpike":false},{"slot":9,"x":7943.446,"y":11608.951,"valid":true,"hp":0,"shield":0,"overheal":0,"alive":false,"weapon":"Vandal","mag":null,"money":0,"kills":3,"deaths":2,"assists":0,"hasSpike":false}],"activeAbilities":0,"activeGroundVolumes":0,"activeDoors":0,"recentShots":0,"recentKills":0,"roundDeaths":9,"spike":{"status":"planted","carrierSlot":null,"site":null,"plantMs":363300,"remainingSec":11.000999999999998}}]`

// TestFrameStateGolden pins the frame state of one real v2t replay at six
// moments, so a change to the adapter, the pose sampler or the state
// computation cannot drift silently.
func TestFrameStateGolden(t *testing.T) {

	frames := goldenFrames(t)
	got, err := json.MarshalIndent(frames, "", "  ")
	if err != nil {
		t.Fatalf("marshal frames: %v", err)
	}
	var want any
	if err := json.Unmarshal([]byte(goldenWant), &want); err != nil {
		t.Fatalf("the golden expectation is not valid JSON: %v", err)
	}
	var gotAny any
	if err := json.Unmarshal(got, &gotAny); err != nil {
		t.Fatalf("unmarshal frames: %v", err)
	}
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(gotAny)
	if string(wantJSON) != string(gotJSON) {
		wantIndented, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("frame state drifted from the golden snapshot:\n--- got ---\n%s\n--- want ---\n%s", got, wantIndented)
	}
}
