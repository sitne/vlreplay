package minimap

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// fixtureConfig is the on-disk format for the opt-in real-frame integration
// test. Set VLREPLAY_DETECT_FIXTURE to a JSON file like:
//
//	{
//	  "frame": "frame.png",
//	  "background": "background.png",
//	  "map": "map.png",
//	  "agent": "jett",
//	  "agent_icon": "jett.png",
//	  "role": "atk",
//	  "transform": {"x0": 0, "y0": 20, "size": 415, "rotK": 0},
//	  "roi": [0, 20, 520, 480],
//	  "expect": [{"x": 123, "y": 456, "role": "atk", "agent": "jett"}]
//	}
//
// Relative paths resolve next to the JSON file. "expect" may be empty; the
// test then only asserts that detection completes without an error.
type fixtureConfig struct {
	Frame      string `json:"frame"`
	Background string `json:"background"`
	Map        string `json:"map"`
	Agent      string `json:"agent"`
	AgentIcon  string `json:"agent_icon"`
	Role       string `json:"role"`
	Transform  struct {
		X0   int `json:"x0"`
		Y0   int `json:"y0"`
		Size int `json:"size"`
		RotK int `json:"rotK"`
	} `json:"transform"`
	ROI    [4]int `json:"roi"`
	Expect []struct {
		X         float64 `json:"x"`
		Y         float64 `json:"y"`
		Role      string  `json:"role"`
		Agent     string  `json:"agent"`
		Tolerance float64 `json:"tolerance"`
	} `json:"expect"`
}

func TestDetectRealFrameFixture(t *testing.T) {
	path := os.Getenv("VLREPLAY_DETECT_FIXTURE")
	if path == "" {
		t.Skip("set VLREPLAY_DETECT_FIXTURE to a fixture JSON to run the real-frame integration test")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var cfg fixtureConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	base := filepath.Dir(path)
	load := func(name string) image.Image {
		if name == "" {
			return nil
		}
		p := name
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %s: %v", p, err)
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			t.Fatalf("decode %s: %v", p, err)
		}
		return img
	}

	frame := load(cfg.Frame)
	if frame == nil {
		t.Fatal("fixture frame is required")
	}
	icon := load(cfg.AgentIcon)
	if icon == nil {
		t.Fatal("fixture agent_icon is required")
	}
	if cfg.Agent == "" {
		t.Fatal("fixture agent is required")
	}
	detector, err := NewClassicalDetector(ClassicalConfig{
		Transform: Transform{
			RotK: cfg.Transform.RotK,
			X0:   cfg.Transform.X0,
			Y0:   cfg.Transform.Y0,
			Size: cfg.Transform.Size,
		},
		AgentIcons:    map[string]image.Image{cfg.Agent: icon},
		AttackAgents:  roleAgents(cfg.Role, cfg.Agent, RoleAttack),
		DefenseAgents: roleAgents(cfg.Role, cfg.Agent, RoleDefense),
		Background:    load(cfg.Background),
		Map:           load(cfg.Map),
	})
	if err != nil {
		t.Fatalf("NewClassicalDetector: %v", err)
	}
	cands, err := detector.Detect(frame, image.Rect(cfg.ROI[0], cfg.ROI[1], cfg.ROI[0]+cfg.ROI[2], cfg.ROI[1]+cfg.ROI[3]))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	t.Logf("detected %d candidates: %+v", len(cands), cands)
	for _, want := range cfg.Expect {
		tol := want.Tolerance
		if tol <= 0 {
			tol = 3
		}
		found := false
		for _, c := range cands {
			if want.Role != "" && c.Role != want.Role {
				continue
			}
			if want.Agent != "" && c.Agent != want.Agent {
				continue
			}
			if math.Hypot(c.PX-want.X, c.PY-want.Y) <= tol {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no candidate within %.1f px of (%.1f, %.1f) role=%q agent=%q", tol, want.X, want.Y, want.Role, want.Agent)
		}
	}
}

func roleAgents(role, agent, want string) []string {
	if role != want || agent == "" {
		return nil
	}
	return []string{agent}
}
