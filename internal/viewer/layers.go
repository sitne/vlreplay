package viewer

// Layers holds the display layer visibility flags shared across Native UI,
// Web UI, and standalone tactical strat boards.
type Layers struct {
	ShowVision    bool `json:"showVision"`
	WallOcclusion bool `json:"wallOcclusion"`
	ShowAbilities bool `json:"showAbilities"`
	ShowTracers   bool `json:"showTracers"`
	ShowTrails    bool `json:"showTrails"`
	ShowCallouts  bool `json:"showCallouts"`
	ShowKillFeed  bool `json:"showKillFeed"`
	ShowHPBars    bool `json:"showHPBars"`
	ShowRuler     bool `json:"showRuler"`
}

// DefaultLayers returns the standard initial layer visibility.
func DefaultLayers() Layers {
	return Layers{
		ShowVision:    true,
		WallOcclusion: true,
		ShowAbilities: true,
		ShowTracers:   true,
		ShowTrails:    false,
		ShowCallouts:  true,
		ShowKillFeed:  true,
		ShowHPBars:    true,
		ShowRuler:     true,
	}
}
