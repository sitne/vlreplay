package assets

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/sitne/vlreplay/internal/config"
)

var (
	nonIDCharsRe   = regexp.MustCompile(`[^a-z0-9_-]`)
	nonSlugCharsRe = regexp.MustCompile(`[^a-z0-9-]+`)
)

// MapCallout represents a named region on a VALORANT map.
type MapCallout struct {
	RegionName      string  `json:"regionName"`
	SuperRegionName string  `json:"superRegionName"`
	X               float64 `json:"x"`
	Y               float64 `json:"y"`
	Z               float64 `json:"z"`
}

// MapAsset matches vlrr/frontend AssetsMetadata.mapsByUrl entries.
type MapAsset struct {
	UUID             string       `json:"uuid"`
	DisplayName      string       `json:"displayName"`
	MapURL           string       `json:"mapUrl"`
	DisplayIconPath  *string      `json:"displayIconPath"`
	ListViewIconPath *string      `json:"listViewIconPath"`
	XMultiplier      float64      `json:"xMultiplier"`
	YMultiplier      float64      `json:"yMultiplier"`
	XScalarToAdd     float64      `json:"xScalarToAdd"`
	YScalarToAdd     float64      `json:"yScalarToAdd"`
	Callouts         []MapCallout `json:"callouts"`
}

// AbilityAsset describes one agent ability icon and metadata.
type AbilityAsset struct {
	Slot        string  `json:"slot"`
	DisplayName string  `json:"displayName"`
	IconPath    *string `json:"iconPath"`
}

// AgentAsset matches vlrr/frontend AssetsMetadata.agentsByUuid/agentsByDev entries.
type AgentAsset struct {
	UUID          string                  `json:"uuid"`
	DisplayName   string                  `json:"displayName"`
	DeveloperName string                  `json:"developerName"`
	Role          string                  `json:"role"`
	RoleColor     string                  `json:"roleColor"`
	IconPath      *string                 `json:"iconPath"`
	KillfeedPath  *string                 `json:"killfeedPath"`
	Abilities     map[string]AbilityAsset `json:"abilities"`
}

// WeaponAsset matches vlrr/frontend AssetsMetadata.weaponsByName entries.
type WeaponAsset struct {
	UUID               string  `json:"uuid"`
	DisplayName        string  `json:"displayName"`
	Category           string  `json:"category"`
	AssetPath          string  `json:"assetPath,omitempty"`
	KillStreamIconPath *string `json:"killStreamIconPath"`
	DisplayIconPath    *string `json:"displayIconPath"`
}

// Metadata matches the unified frontend AssetsMetadata contract.
type Metadata struct {
	MapsByUrl     map[string]MapAsset    `json:"mapsByUrl"`
	AgentsByUuid  map[string]AgentAsset  `json:"agentsByUuid"`
	AgentsByDev   map[string]AgentAsset  `json:"agentsByDev"`
	WeaponsByName map[string]WeaponAsset `json:"weaponsByName"`
}

var roleColors = map[string]string{
	"Duelist":    "#ff5b6e",
	"Initiator":  "#6be29b",
	"Controller": "#a78bfa",
	"Sentinel":   "#5cc8ff",
}

//go:embed callout_overrides.json
var calloutUVOverridesJSON []byte

// calloutUVOverrides reproduces vlrr's verified room-center label fixes,
// loaded from the embedded callout_overrides.json catalog.
var calloutUVOverrides map[string]map[string][2]float64

func init() {
	if err := json.Unmarshal(calloutUVOverridesJSON, &calloutUVOverrides); err != nil {
		panic("decode embedded callout_overrides.json: " + err.Error())
	}
}

// Store merges vlrr cached metadata & images with v2t gs local assets for offline reliability.
type Store struct {
	mu    sync.Mutex
	paths config.Paths
	cache *Metadata
}

// NewStore builds an asset Store over v2t and vlrr asset directories.
func NewStore(paths config.Paths) *Store {
	return &Store{paths: paths}
}

func stableID(rawUUID, seed string) string {
	clean := nonIDCharsRe.ReplaceAllString(strings.ToLower(rawUUID), "")
	if clean != "" {
		return clean
	}
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:6])
}

func slugify(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "/", "-")
	s = nonSlugCharsRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Store) localFileExists(relKey string) bool {
	p, err := s.ResolveImagePath(relKey)
	if err != nil {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// pickAssetURL returns /assets/<primary> if present locally, otherwise /assets/<fallback> if present locally.
func (s *Store) pickAssetURL(candidates ...string) *string {
	for _, key := range candidates {
		if key == "" {
			continue
		}
		if s.localFileExists(key) {
			return strPtr("/assets/" + key)
		}
	}
	return nil
}

// Reload drops the in-memory metadata cache and reloads assets from disk.
func (s *Store) Reload() (*Metadata, error) {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
	return s.GetMetadata()
}

// GetMetadata parses and caches unified AssetsMetadata from local vlrr & v2t caches.
// It returns an error when no map, agent or weapon metadata was found at all:
// a clean machine without the asset bundle must not look like a loaded one.
// A partial set (say only the map art) is still returned as usable metadata.
func (s *Store) GetMetadata() (*Metadata, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil {
		return s.cache, nil
	}

	meta := &Metadata{
		MapsByUrl:     map[string]MapAsset{},
		AgentsByUuid:  map[string]AgentAsset{},
		AgentsByDev:   map[string]AgentAsset{},
		WeaponsByName: map[string]WeaponAsset{},
	}

	// Keep the cached artwork authoritative, then overlay the freshly synced
	// valorant-api catalog for names/callouts/transforms. The synced catalog's
	// image fields are remote URLs, so mergeSyncedMetadata only uses them when
	// no local artwork exists.
	s.loadVLRRAssets(meta)
	s.mergeV2TGSAssets(meta)
	if strings.TrimSpace(s.paths.BundledAssetsDir) != "" {
		bundled := &Metadata{
			MapsByUrl:     map[string]MapAsset{},
			AgentsByUuid:  map[string]AgentAsset{},
			AgentsByDev:   map[string]AgentAsset{},
			WeaponsByName: map[string]WeaponAsset{},
		}
		s.loadValorantAPIDir(bundled, s.paths.BundledAssetsDir, "bundled")
		mergeSyncedMetadata(meta, bundled)
	}
	if strings.TrimSpace(s.paths.LocalAssetsDir) != "" {
		synced := &Metadata{
			MapsByUrl:     map[string]MapAsset{},
			AgentsByUuid:  map[string]AgentAsset{},
			AgentsByDev:   map[string]AgentAsset{},
			WeaponsByName: map[string]WeaponAsset{},
		}
		s.loadValorantAPIDir(synced, s.paths.LocalAssetsDir, "local")
		mergeSyncedMetadata(meta, synced)
	}

	aliases := map[string]string{
		"compact pistol": "bandit",
		"knife":          "melee",
		"tactical knife": "melee",
	}
	for alias, target := range aliases {
		if w, ok := meta.WeaponsByName[target]; ok {
			if _, exists := meta.WeaponsByName[alias]; !exists {
				meta.WeaponsByName[alias] = w
			}
		}
	}

	if meta.empty() {
		return nil, fmt.Errorf("assets: no map, agent or weapon metadata found (v2t assets: %s; vlrr assets: %s)",
			assetDirOrNone(s.paths.V2TAssetsDir), assetDirOrNone(s.paths.VLRRAssetsDir))
	}

	s.cache = meta
	return meta, nil
}

// empty reports whether the metadata carries nothing at all. A partial set
// (maps without agents, say) is still usable and not empty.
func (m *Metadata) empty() bool {
	return len(m.MapsByUrl) == 0 && len(m.AgentsByUuid) == 0 && len(m.WeaponsByName) == 0
}

// assetDirOrNone names an asset directory for an error message: "(not found)"
// when resolution found none.
func assetDirOrNone(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return "(not found)"
	}
	return dir
}

// ResolveImagePath resolves a relative key like "vlrr/maps/foo.png" or "v2t/maps/lotus.webp".
func (s *Store) ResolveImagePath(relKey string) (string, error) {
	clean := strings.TrimLeft(strings.ReplaceAll(relKey, "\\", "/"), "/")
	if clean == "" || strings.Contains(clean, "..") {
		return "", os.ErrNotExist
	}
	var baseDir, sub string
	switch {
	case strings.HasPrefix(clean, "bundled/"):
		baseDir = filepath.Join(s.paths.BundledAssetsDir, "images")
		sub = strings.TrimPrefix(clean, "bundled/")
	case strings.HasPrefix(clean, "local/"):
		baseDir = filepath.Join(s.paths.LocalAssetsDir, "images")
		sub = strings.TrimPrefix(clean, "local/")
	case strings.HasPrefix(clean, "vlrr/"):
		baseDir = filepath.Join(s.paths.VLRRAssetsDir, "images")
		sub = strings.TrimPrefix(clean, "vlrr/")
	case strings.HasPrefix(clean, "v2t/"):
		baseDir = s.paths.V2TAssetsDir
		sub = strings.TrimPrefix(clean, "v2t/")
	default:
		return "", os.ErrNotExist
	}
	if baseDir == "" {
		return "", os.ErrNotExist
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(filepath.Join(absBase, filepath.FromSlash(sub)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", os.ErrNotExist
	}
	return absTarget, nil
}

func (s *Store) loadVLRRAssets(meta *Metadata) {
	if s.paths.VLRRAssetsDir == "" {
		return
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.VLRRAssetsDir, "maps.json")); err == nil {
		var env struct {
			Data []struct {
				UUID         string  `json:"uuid"`
				DisplayName  string  `json:"displayName"`
				MapURL       string  `json:"mapUrl"`
				XMultiplier  float64 `json:"xMultiplier"`
				YMultiplier  float64 `json:"yMultiplier"`
				XScalarToAdd float64 `json:"xScalarToAdd"`
				YScalarToAdd float64 `json:"yScalarToAdd"`
				Callouts     []struct {
					RegionName      string `json:"regionName"`
					SuperRegionName string `json:"superRegionName"`
					Location        struct {
						X float64 `json:"x"`
						Y float64 `json:"y"`
						Z float64 `json:"z"`
					} `json:"location"`
				} `json:"callouts"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			for _, m := range env.Data {
				if m.MapURL == "" {
					continue
				}
				idStr := stableID(m.UUID, m.MapURL)
				slug := slugify(m.DisplayName)
				ovMap := calloutUVOverrides[m.MapURL]
				callouts := make([]MapCallout, 0, len(m.Callouts))
				for _, c := range m.Callouts {
					cx, cy := c.Location.X, c.Location.Y
					if ov, ok := ovMap[c.SuperRegionName+"|"+c.RegionName]; ok && m.XMultiplier != 0 && m.YMultiplier != 0 {
						cx = (ov[1] - m.YScalarToAdd) / m.YMultiplier
						cy = (ov[0] - m.XScalarToAdd) / m.XMultiplier
					}
					callouts = append(callouts, MapCallout{
						RegionName:      c.RegionName,
						SuperRegionName: c.SuperRegionName,
						X:               cx,
						Y:               cy,
						Z:               c.Location.Z,
					})
				}
				origUUID := strings.ToLower(m.UUID)
				if origUUID == "" {
					origUUID = idStr
				}
				meta.MapsByUrl[m.MapURL] = MapAsset{
					UUID:             origUUID,
					DisplayName:      m.DisplayName,
					MapURL:           m.MapURL,
					DisplayIconPath:  s.pickAssetURL("vlrr/maps/"+idStr+"_displayicon.png", "v2t/maps/"+slug+".webp"),
					ListViewIconPath: s.pickAssetURL("vlrr/maps/" + idStr + "_listview.png"),
					XMultiplier:      m.XMultiplier,
					YMultiplier:      m.YMultiplier,
					XScalarToAdd:     m.XScalarToAdd,
					YScalarToAdd:     m.YScalarToAdd,
					Callouts:         callouts,
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.VLRRAssetsDir, "agents.json")); err == nil {
		var env struct {
			Data []struct {
				UUID          string `json:"uuid"`
				DisplayName   string `json:"displayName"`
				DeveloperName string `json:"developerName"`
				Role          struct {
					DisplayName string `json:"displayName"`
				} `json:"role"`
				Abilities []struct {
					Slot        string `json:"slot"`
					DisplayName string `json:"displayName"`
				} `json:"abilities"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			for _, a := range env.Data {
				idStr := stableID(a.UUID, a.DeveloperName+":"+a.DisplayName)
				slug := slugify(a.DisplayName)
				abilities := make(map[string]AbilityAsset, len(a.Abilities))
				for _, ab := range a.Abilities {
					slotLower := nonIDCharsRe.ReplaceAllString(strings.ToLower(ab.Slot), "")
					if slotLower == "" {
						slotLower = "unknown"
					}
					abilities[ab.Slot] = AbilityAsset{
						Slot:        ab.Slot,
						DisplayName: ab.DisplayName,
						IconPath:    s.pickAssetURL("vlrr/agents/"+idStr+"_ability_"+slotLower+".png", "v2t/abilities/"+slug+"/"+slotLower+".webp"),
					}
				}
				origUUID := strings.ToLower(a.UUID)
				if origUUID == "" {
					origUUID = idStr
				}
				rc := roleColors[a.Role.DisplayName]
				if rc == "" {
					rc = "#94a3b8"
				}
				entry := AgentAsset{
					UUID:          origUUID,
					DisplayName:   a.DisplayName,
					DeveloperName: a.DeveloperName,
					Role:          a.Role.DisplayName,
					RoleColor:     rc,
					IconPath:      s.pickAssetURL("vlrr/agents/"+idStr+"_icon.png", "v2t/agents/"+slug+".webp"),
					KillfeedPath:  s.pickAssetURL("vlrr/agents/"+idStr+"_killfeed.png", "v2t/agents/"+slug+"_killfeed.webp"),
					Abilities:     abilities,
				}
				meta.AgentsByUuid[origUUID] = entry
				if a.DeveloperName != "" {
					meta.AgentsByDev[strings.ToLower(a.DeveloperName)] = entry
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.VLRRAssetsDir, "weapons.json")); err == nil {
		var env struct {
			Data []struct {
				UUID        string `json:"uuid"`
				DisplayName string `json:"displayName"`
				ShopData    *struct {
					Category string `json:"category"`
				} `json:"shopData"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			for _, w := range env.Data {
				if w.DisplayName == "" {
					continue
				}
				idStr := stableID(w.UUID, "weapon:"+w.DisplayName)
				slug := slugify(w.DisplayName)
				cat := ""
				if w.ShopData != nil {
					cat = strings.ToLower(w.ShopData.Category)
				}
				origUUID := strings.ToLower(w.UUID)
				if origUUID == "" {
					origUUID = idStr
				}
				meta.WeaponsByName[strings.ToLower(w.DisplayName)] = WeaponAsset{
					UUID:               origUUID,
					DisplayName:        w.DisplayName,
					Category:           cat,
					KillStreamIconPath: s.pickAssetURL("vlrr/weapons/"+idStr+"_killstream.png", "v2t/weapons/"+slug+"_kill.webp", "v2t/weapons/"+slug+".webp"),
					DisplayIconPath:    s.pickAssetURL("vlrr/weapons/"+idStr+"_display.png", "v2t/weapons/"+slug+".webp"),
				}
			}
		}
	}
}

func formatDashedUUID(raw string) string {
	clean := strings.ReplaceAll(strings.ToLower(raw), "-", "")
	if len(clean) != 32 {
		return strings.ToLower(raw)
	}
	return clean[:8] + "-" + clean[8:12] + "-" + clean[12:16] + "-" + clean[16:20] + "-" + clean[20:]
}

func mapURLFromLevel(level, mapPath string) string {
	if level == "" {
		return ""
	}
	if strings.Contains(mapPath, "/Maps/") {
		// ShooterGame/Content/Maps/Infinity/Infinity_PrimaryAsset -> /Game/Maps/Infinity/Infinity
		p := strings.TrimPrefix(mapPath, "ShooterGame/Content")
		p = strings.TrimSuffix(p, "_PrimaryAsset")
		return "/Game" + p
	}
	return "/Game/Maps/" + level + "/" + level
}

func (s *Store) mergeV2TGSAssets(meta *Metadata) {
	if s.paths.V2TAssetsDir == "" {
		return
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.V2TAssetsDir, "maps.json")); err == nil {
		var gsMaps []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Slug      string `json:"slug"`
			Level     string `json:"level"`
			Path      string `json:"path"`
			Transform struct {
				XMultiplier  float64 `json:"xMultiplier"`
				YMultiplier  float64 `json:"yMultiplier"`
				XScalarToAdd float64 `json:"xScalarToAdd"`
				YScalarToAdd float64 `json:"yScalarToAdd"`
			} `json:"transform"`
			Callouts []struct {
				Name  string  `json:"name"`
				Super string  `json:"super"`
				X     float64 `json:"x"`
				Y     float64 `json:"y"`
				Z     float64 `json:"z"`
			} `json:"callouts"`
		}
		if json.Unmarshal(raw, &gsMaps) == nil {
			for _, gm := range gsMaps {
				mapURL := mapURLFromLevel(gm.Level, gm.Path)
				if mapURL == "" || gm.Transform.XMultiplier == 0 {
					continue
				}
				slug := slugify(gm.Slug)
				if slug == "" {
					slug = slugify(gm.Name)
				}
				existing, exists := meta.MapsByUrl[mapURL]
				if exists {
					// Fill missing displayIconPath with v2t 1024px WebP if vlrr PNG is not cached.
					if existing.DisplayIconPath == nil {
						existing.DisplayIconPath = s.pickAssetURL("v2t/maps/" + slug + ".webp")
						meta.MapsByUrl[mapURL] = existing
					}
					continue
				}
				callouts := make([]MapCallout, 0, len(gm.Callouts))
				for _, c := range gm.Callouts {
					super := c.Super
					if super == "AttackerSide" {
						super = "Attacker Side"
					} else if super == "DefenderSide" {
						super = "Defender Side"
					}
					callouts = append(callouts, MapCallout{
						RegionName:      c.Name,
						SuperRegionName: super,
						X:               c.X,
						Y:               c.Y,
						Z:               c.Z,
					})
				}
				meta.MapsByUrl[mapURL] = MapAsset{
					UUID:            formatDashedUUID(gm.ID),
					DisplayName:     gm.Name,
					MapURL:          mapURL,
					DisplayIconPath: s.pickAssetURL("v2t/maps/" + slug + ".webp"),
					XMultiplier:     gm.Transform.XMultiplier,
					YMultiplier:     gm.Transform.YMultiplier,
					XScalarToAdd:    gm.Transform.XScalarToAdd,
					YScalarToAdd:    gm.Transform.YScalarToAdd,
					Callouts:        callouts,
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.V2TAssetsDir, "agents.json")); err == nil {
		var gsAgents []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Slug      string `json:"slug"`
			DevName   string `json:"devName"`
			Role      string `json:"role"`
			Abilities []struct {
				Slot string `json:"slot"`
				Name string `json:"name"`
			} `json:"abilities"`
		}
		if json.Unmarshal(raw, &gsAgents) == nil {
			for _, ga := range gsAgents {
				uuid := formatDashedUUID(ga.ID)
				slug := slugify(ga.Slug)
				if slug == "" {
					slug = slugify(ga.Name)
				}
				existing, exists := meta.AgentsByUuid[uuid]
				if exists {
					if existing.IconPath == nil {
						existing.IconPath = s.pickAssetURL("v2t/agents/" + slug + ".webp")
					}
					if existing.KillfeedPath == nil {
						existing.KillfeedPath = s.pickAssetURL("v2t/agents/"+slug+"_killfeed.webp", "v2t/agents/"+slug+".webp")
					}
					for k, ab := range existing.Abilities {
						if ab.IconPath == nil {
							ab.IconPath = s.pickAssetURL("v2t/abilities/" + slug + "/" + strings.ToLower(ab.Slot) + ".webp")
							existing.Abilities[k] = ab
						}
					}
					meta.AgentsByUuid[uuid] = existing
					if ga.DevName != "" {
						meta.AgentsByDev[strings.ToLower(ga.DevName)] = existing
					}
					continue
				}

				abilities := make(map[string]AbilityAsset, len(ga.Abilities))
				for _, ab := range ga.Abilities {
					abilities[ab.Slot] = AbilityAsset{
						Slot:        ab.Slot,
						DisplayName: ab.Name,
						IconPath:    s.pickAssetURL("v2t/abilities/" + slug + "/" + strings.ToLower(ab.Slot) + ".webp"),
					}
				}
				rc := roleColors[ga.Role]
				if rc == "" {
					rc = "#94a3b8"
				}
				entry := AgentAsset{
					UUID:          uuid,
					DisplayName:   ga.Name,
					DeveloperName: ga.DevName,
					Role:          ga.Role,
					RoleColor:     rc,
					IconPath:      s.pickAssetURL("v2t/agents/" + slug + ".webp"),
					KillfeedPath:  s.pickAssetURL("v2t/agents/"+slug+"_killfeed.webp", "v2t/agents/"+slug+".webp"),
					Abilities:     abilities,
				}
				meta.AgentsByUuid[uuid] = entry
				if ga.DevName != "" {
					meta.AgentsByDev[strings.ToLower(ga.DevName)] = entry
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(s.paths.V2TAssetsDir, "weapons.json")); err == nil {
		var gsWeapons []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Slug     string `json:"slug"`
			Category string `json:"category"`
		}
		if json.Unmarshal(raw, &gsWeapons) == nil {
			for _, gw := range gsWeapons {
				low := strings.ToLower(gw.Name)
				slug := slugify(gw.Slug)
				if slug == "" {
					slug = slugify(gw.Name)
				}
				if w, exists := meta.WeaponsByName[low]; exists {
					if w.KillStreamIconPath == nil {
						w.KillStreamIconPath = s.pickAssetURL("v2t/weapons/"+slug+"_kill.webp", "v2t/weapons/"+slug+".webp")
					}
					if w.DisplayIconPath == nil {
						w.DisplayIconPath = s.pickAssetURL("v2t/weapons/" + slug + ".webp")
					}
					meta.WeaponsByName[low] = w
					continue
				}
				meta.WeaponsByName[low] = WeaponAsset{
					UUID:               formatDashedUUID(gw.ID),
					DisplayName:        gw.Name,
					Category:           strings.ToLower(gw.Category),
					KillStreamIconPath: s.pickAssetURL("v2t/weapons/"+slug+"_kill.webp", "v2t/weapons/"+slug+".webp"),
					DisplayIconPath:    s.pickAssetURL("v2t/weapons/" + slug + ".webp"),
				}
			}
		}
	}
}
