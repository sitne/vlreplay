package spec

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

const (
	metaFileName   = "meta.json"
	mapsFileName   = "maps.json"
	agentsFileName = "agents.json"
	rulesFileName  = "rules.json"
)

type FSStore struct {
	fsys   fs.FS
	dir    string
	scoped bool
}

var _ Store = (*FSStore)(nil)

func NewFSStore(dir string) *FSStore {
	return &FSStore{fsys: os.DirFS(dir), dir: dir, scoped: true}
}

func NewFSStoreFromFS(fsys fs.FS, root string) *FSStore {
	return &FSStore{fsys: fsys, dir: root, scoped: false}
}

func (s *FSStore) LoadSnapshot(ctx context.Context) (*Snapshot, error) {
	if s == nil || s.fsys == nil {
		return nil, fmt.Errorf("%w: store is not initialized", ErrInvalidSnapshot)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var rm rawMeta
	if err := s.readJSON(ctx, metaFileName, &rm); err != nil {
		return nil, err
	}
	meta, err := rm.toMeta()
	if err != nil {
		return nil, err
	}

	maps, err := s.loadMaps(ctx)
	if err != nil {
		return nil, err
	}
	agents, err := s.loadAgents(ctx)
	if err != nil {
		return nil, err
	}

	var rr rawRules
	if err := s.readJSON(ctx, rulesFileName, &rr); err != nil {
		return nil, err
	}
	return NewSnapshot(meta, maps, agents, rr.Spike, rr.Game)
}

func (s *FSStore) readJSON(ctx context.Context, name string, dst any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	filePath := name
	if !s.scoped && s.dir != "" && s.dir != "." {
		filePath = path.Join(s.dir, name)
	}

	data, err := fs.ReadFile(s.fsys, filePath)
	if err != nil {
		return fmt.Errorf("spec: read %s: %w", name, err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("spec: decode %s: %w", name, err)
	}
	return nil
}

func (s *FSStore) loadMaps(ctx context.Context) ([]MapSpec, error) {
	var raw json.RawMessage
	if err := s.readJSON(ctx, mapsFileName, &raw); err != nil {
		return nil, err
	}
	var list []rawMap
	if trimmed := strings.TrimSpace(string(raw)); strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("spec: decode %s: %w", mapsFileName, err)
		}
	} else {
		var env struct {
			Maps []rawMap `json:"maps"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, fmt.Errorf("spec: decode %s: %w", mapsFileName, err)
		}
		list = env.Maps
	}
	out := make([]MapSpec, len(list))
	for i, rm := range list {
		out[i] = rm.toMapSpec()
	}
	return out, nil
}

func (s *FSStore) loadAgents(ctx context.Context) ([]AgentSpec, error) {
	var raw json.RawMessage
	if err := s.readJSON(ctx, agentsFileName, &raw); err != nil {
		return nil, err
	}
	var list []rawAgent
	if trimmed := strings.TrimSpace(string(raw)); strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("spec: decode %s: %w", agentsFileName, err)
		}
	} else {
		var env struct {
			Agents []rawAgent `json:"agents"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, fmt.Errorf("spec: decode %s: %w", agentsFileName, err)
		}
		list = env.Agents
	}
	out := make([]AgentSpec, len(list))
	for i, ra := range list {
		out[i] = ra.toAgentSpec()
	}
	return out, nil
}

type rawMeta struct {
	SchemaVersion string `json:"schema_version"`
	Build         string `json:"build"`
	Source        string `json:"source"`
	FetchedAt     string `json:"fetched_at"`
}

func (r rawMeta) toMeta() (Meta, error) {
	var fetchedAt time.Time
	if strings.TrimSpace(r.FetchedAt) != "" {
		t, err := time.Parse(time.RFC3339, r.FetchedAt)
		if err != nil {
			return Meta{}, fmt.Errorf("spec: decode %s: invalid fetched_at %q: %w", metaFileName, r.FetchedAt, err)
		}
		fetchedAt = t
	}
	return Meta{SchemaVersion: r.SchemaVersion, Build: r.Build, Source: r.Source, FetchedAt: fetchedAt}, nil
}

type rawMap struct {
	Slug        string       `json:"slug"`
	DisplayName string       `json:"display_name"`
	UUID        string       `json:"uuid"`
	AssetPath   string       `json:"asset_path"`
	Coordinates string       `json:"coordinates"`
	MinimapPath string       `json:"minimap_path"`
	Transform   Transform    `json:"transform"`
	Callouts    []rawCallout `json:"callouts"`
	Markers     []rawMarker  `json:"markers"`
}

func (r rawMap) toMapSpec() MapSpec {
	callouts := make([]Callout, len(r.Callouts))
	for i, c := range r.Callouts {
		var box CalloutBox
		hasBox := c.Box != nil
		if hasBox {
			box = *c.Box
		}
		callouts[i] = Callout{RegionName: c.RegionName, SuperRegionName: c.SuperRegionName, Location: c.Location, HasBox: hasBox, Box: box}
	}
	markers := make([]Marker, len(r.Markers))
	for i, mk := range r.Markers {
		markers[i] = Marker{ID: mk.ID, Kind: mk.Kind, Label: mk.Label, Site: mk.Site, LinkID: mk.LinkID, TargetID: mk.TargetID, OneWay: mk.OneWay, Position: mk.Position, Radius: mk.Radius}
	}
	return MapSpec{Slug: r.Slug, DisplayName: r.DisplayName, UUID: r.UUID, AssetPath: r.AssetPath, Coordinates: r.Coordinates, MinimapPath: r.MinimapPath, Transform: r.Transform, callouts: callouts, markers: markers}
}

type rawCallout struct {
	RegionName      string      `json:"region_name"`
	SuperRegionName string      `json:"super_region_name"`
	Location        [3]float64  `json:"location"`
	Box             *CalloutBox `json:"box"`
}

type rawMarker struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Label    string     `json:"label"`
	Site     string     `json:"site"`
	LinkID   string     `json:"link_id"`
	TargetID string     `json:"target_id"`
	OneWay   bool       `json:"one_way"`
	Position [3]float64 `json:"position"`
	Radius   float64    `json:"radius"`
}

type rawAgent struct {
	Slug        string        `json:"slug"`
	DisplayName string        `json:"display_name"`
	UUID        string        `json:"uuid"`
	Role        string        `json:"role"`
	Description string        `json:"description"`
	IconPath    string        `json:"icon_path"`
	Abilities   []AbilitySpec `json:"abilities"`
}

func (r rawAgent) toAgentSpec() AgentSpec {
	return AgentSpec{Slug: r.Slug, DisplayName: r.DisplayName, UUID: r.UUID, Role: r.Role, Description: r.Description, IconPath: r.IconPath, abilities: r.Abilities}
}

type rawRules struct {
	Spike SpikeRules `json:"spike"`
	Game  GameSpec   `json:"game"`
}
