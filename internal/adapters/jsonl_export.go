package adapters

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/sitne/vlreplay/internal/pipeline"
	"github.com/sitne/vlreplay/internal/solver"
)

type evalFrame struct {
	FrameIdx    int          `json:"frame_idx"`
	TimestampMs float64      `json:"timestamp_ms"`
	IsLive      bool         `json:"is_live"`
	Players     []evalPlayer `json:"players"`
	Spike       *evalSpike   `json:"spike"`
	Events      []evalEvent  `json:"events"`
}

type evalPlayer struct {
	ID           string   `json:"id"`
	XCm          float64  `json:"x_cm"`
	YCm          float64  `json:"y_cm"`
	ViewAngleDeg *float64 `json:"view_angle_deg,omitempty"`
	RingType     string   `json:"ring_type"`
}

type evalSpike struct {
	XCm float64 `json:"x_cm"`
	YCm float64 `json:"y_cm"`
}

type evalEvent struct {
	Type        string  `json:"type"`
	TimestampMs float64 `json:"timestamp_ms"`
}

// ExportEvalJSONL writes pipeline.Output in the exact EVAL-001 JSONL schema
// expected by ml/eval_harness/metrics.py.
func ExportEvalJSONL(w io.Writer, out *pipeline.Output) error {
	if w == nil {
		return errors.New("adapters: nil writer")
	}
	if out == nil {
		return errors.New("adapters: nil pipeline output")
	}

	// Build timestamp -> active player states from solved rounds.
	playersByTs := make(map[int64][]evalPlayer)
	for _, r := range out.Rounds {
		if len(r.Payload) == 0 {
			continue
		}
		var ro solver.RoundOutput
		if err := json.Unmarshal(r.Payload, &ro); err != nil {
			return fmt.Errorf("adapters: unmarshal round %d output: %w", r.RoundIndex, err)
		}
		for ti, tMs := range ro.Timestamps {
			var players []evalPlayer
			for slot := 0; slot < solver.NumSlots; slot++ {
				if ti >= len(ro.Tracks[slot]) {
					continue
				}
				st := ro.Tracks[slot][ti]
				if !st.Alive {
					continue
				}
				ep := evalPlayer{
					ID:       fmt.Sprintf("p%d", slot),
					XCm:      st.Pos.X,
					YCm:      st.Pos.Y,
					RingType: "normal",
				}
				if st.HasView {
					deg := st.ViewAngleRad * (180.0 / math.Pi)
					ep.ViewAngleDeg = &deg
				}
				players = append(players, ep)
			}
			playersByTs[tMs] = players
		}
	}

	bw := bufio.NewWriter(w)
	for _, prov := range out.Provenance {
		tMs := prov.Timestamp.Milliseconds()
		players := playersByTs[tMs]
		if players == nil {
			players = []evalPlayer{}
		}
		rec := evalFrame{
			FrameIdx:    prov.FrameIndex,
			TimestampMs: float64(tMs),
			IsLive:      prov.Live,
			Players:     players,
			Spike:       nil,
			Events:      []evalEvent{},
		}
		line, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("adapters: marshal eval frame %d: %w", prov.FrameIndex, err)
		}
		if _, err := bw.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return bw.Flush()
}
