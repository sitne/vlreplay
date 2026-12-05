package assets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var syncMu sync.Mutex

const (
	valorantAPIBase    = "https://valorant-api.com/v1"
	valorantAPITimeout = 20 * time.Second
)

type valorantVersionEnvelope struct {
	Status int `json:"status"`
	Data   struct {
		ManifestID      string `json:"manifestId"`
		Branch          string `json:"branch"`
		Version         string `json:"version"`
		BuildVersion    string `json:"buildVersion"`
		RiotClientBuild string `json:"riotClientBuild"`
	} `json:"data"`
}

// SyncFromValorantAPI checks valorant-api.com/v1/version (363 B, English only)
// and updates LocalAssetsDir when the game build changes. On network or schema
// errors it preserves the existing local cache (fail-stale).
func (s *Store) SyncFromValorantAPI(ctx context.Context) (bool, error) {
	syncMu.Lock()
	defer syncMu.Unlock()
	if s.paths.LocalAssetsDir == "" {
		return false, errors.New("local assets directory is not configured")
	}
	client := &http.Client{Timeout: valorantAPITimeout}

	verRaw, err := fetchValorantAPI(ctx, client, valorantAPIBase+"/version")
	if err != nil {
		return false, fmt.Errorf("fetch version: %w", err)
	}
	var verEnv valorantVersionEnvelope
	if err := json.Unmarshal(verRaw, &verEnv); err != nil || verEnv.Status != 200 || verEnv.Data.RiotClientBuild == "" {
		return false, errors.New("unexpected valorant-api version response")
	}

	versionFile := filepath.Join(s.paths.LocalAssetsDir, "version.json")
	mapsPath := filepath.Join(s.paths.LocalAssetsDir, "maps.json")
	agentsPath := filepath.Join(s.paths.LocalAssetsDir, "agents.json")
	weaponsPath := filepath.Join(s.paths.LocalAssetsDir, "weapons.json")
	if prevRaw, err := os.ReadFile(versionFile); err == nil {
		var prev valorantVersionEnvelope
		if json.Unmarshal(prevRaw, &prev) == nil &&
			prev.Data.RiotClientBuild == verEnv.Data.RiotClientBuild &&
			fileNonEmpty(mapsPath) &&
			fileNonEmpty(agentsPath) &&
			fileNonEmpty(weaponsPath) {
			// Run the image pass even when some artwork is already on disk: the
			// enqueue skips files that exist, so this completes an interrupted
			// download. The old "any image present" gate left a partial set
			// partial forever (a crash after one of 27 map icons).
			mapsRaw, _ := os.ReadFile(mapsPath)
			agentsRaw, _ := os.ReadFile(agentsPath)
			weaponsRaw, _ := os.ReadFile(weaponsPath)
			if downloadLocalAssetImages(ctx, client, s.paths.LocalAssetsDir, mapsRaw, agentsRaw, weaponsRaw) > 0 {
				_, _ = s.Reload()
				return true, nil
			}
			return false, nil
		}
	}

	if err := os.MkdirAll(s.paths.LocalAssetsDir, 0o755); err != nil {
		return false, err
	}

	endpoints := []struct {
		name string
		url  string
	}{
		{"maps.json", valorantAPIBase + "/maps"},
		{"agents.json", valorantAPIBase + "/agents?isPlayableCharacter=true"},
		{"weapons.json", valorantAPIBase + "/weapons"},
	}
	payloads := make(map[string][]byte, len(endpoints))
	for _, ep := range endpoints {
		raw, err := fetchValorantAPI(ctx, client, ep.url)
		if err != nil {
			return false, fmt.Errorf("fetch %s: %w", ep.name, err)
		}
		var probe struct {
			Status int               `json:"status"`
			Data   []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil || probe.Status != 200 || len(probe.Data) == 0 {
			return false, fmt.Errorf("invalid or empty payload for %s (guard tripped)", ep.name)
		}
		payloads[ep.name] = raw
	}

	for name, raw := range payloads {
		if err := writeFileAtomic(filepath.Join(s.paths.LocalAssetsDir, name), raw); err != nil {
			return false, err
		}
	}
	if err := writeFileAtomic(versionFile, verRaw); err != nil {
		return false, err
	}
	downloadLocalAssetImages(ctx, client, s.paths.LocalAssetsDir, payloads["maps.json"], payloads["agents.json"], payloads["weapons.json"])
	_, _ = s.Reload()
	return true, nil
}

func fetchValorantAPI(ctx context.Context, client *http.Client, targetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
}

func fileNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".asset-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// loadValorantAPIDir loads valorant-api.com envelope JSONs (maps.json,
// agents.json, weapons.json) from a directory such as LocalAssetsDir.
func (s *Store) loadValorantAPIDir(meta *Metadata, dir, prefix string) {
	if dir == "" {
		return
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "maps.json")); err == nil {
		var env struct {
			Data []struct {
				UUID         string  `json:"uuid"`
				DisplayName  string  `json:"displayName"`
				MapURL       string  `json:"mapUrl"`
				DisplayIcon  string  `json:"displayIcon"`
				ListViewIcon string  `json:"listViewIcon"`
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
				mapURL := m.MapURL
				if strings.EqualFold(mapURL, "/Game/Maps/Foxtrot/Foxtrot") {
					mapURL = "/Game/Maps/Foxtrot/Foxtrot"
				}
				overrides := calloutUVOverrides[mapURL]
				callouts := make([]MapCallout, 0, len(m.Callouts))
				for _, c := range m.Callouts {
					x, y := c.Location.X, c.Location.Y
					if overrides != nil && m.XMultiplier != 0 && m.YMultiplier != 0 {
						if ov, ok := overrides[c.SuperRegionName+"|"+c.RegionName]; ok {
							x = (ov[1] - m.YScalarToAdd) / m.YMultiplier
							y = (ov[0] - m.XScalarToAdd) / m.XMultiplier
						}
					}
					callouts = append(callouts, MapCallout{
						RegionName:      c.RegionName,
						SuperRegionName: c.SuperRegionName,
						X:               x,
						Y:               y,
						Z:               c.Location.Z,
					})
				}
				id := stableID(m.UUID, m.DisplayName)
				disp := s.pickAssetURL(prefix + "/maps/" + id + "_display.png")
				if disp == nil && m.DisplayIcon != "" {
					disp = strPtr(m.DisplayIcon)
				}
				list := s.pickAssetURL(prefix + "/maps/" + id + "_list.png")
				if list == nil && m.ListViewIcon != "" {
					list = strPtr(m.ListViewIcon)
				}
				meta.MapsByUrl[mapURL] = MapAsset{
					UUID:             m.UUID,
					DisplayName:      m.DisplayName,
					MapURL:           mapURL,
					DisplayIconPath:  disp,
					ListViewIconPath: list,
					XMultiplier:      m.XMultiplier,
					YMultiplier:      m.YMultiplier,
					XScalarToAdd:     m.XScalarToAdd,
					YScalarToAdd:     m.YScalarToAdd,
					Callouts:         callouts,
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(dir, "agents.json")); err == nil {
		var env struct {
			Data []struct {
				UUID             string `json:"uuid"`
				DisplayName      string `json:"displayName"`
				DeveloperName    string `json:"developerName"`
				DisplayIcon      string `json:"displayIcon"`
				KillfeedPortrait string `json:"killfeedPortrait"`
				IsPlayableChar   bool   `json:"isPlayableCharacter"`
				Role             *struct {
					DisplayName string `json:"displayName"`
					DisplayIcon string `json:"displayIcon"`
				} `json:"role"`
				Abilities []struct {
					Slot        string `json:"slot"`
					DisplayName string `json:"displayName"`
					DisplayIcon string `json:"displayIcon"`
				} `json:"abilities"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			for _, a := range env.Data {
				if !a.IsPlayableChar || a.UUID == "" {
					continue
				}
				roleName := ""
				roleIconURL := ""
				if a.Role != nil {
					roleName = a.Role.DisplayName
					roleIconURL = a.Role.DisplayIcon
				}
				var roleIcon *string
				if rs := slugify(roleName); rs != "" {
					roleIcon = s.pickAssetURL(prefix + "/roles/" + rs + ".png")
				}
				if roleIcon == nil && roleIconURL != "" {
					roleIcon = strPtr(roleIconURL)
				}
				roleColor := roleColors[roleName]
				if roleColor == "" {
					roleColor = "#94a3b8"
				}
				id := stableID(a.UUID, a.DisplayName)
				icon := s.pickAssetURL(prefix + "/agents/" + id + "_icon.png")
				if icon == nil && a.DisplayIcon != "" {
					icon = strPtr(a.DisplayIcon)
				}
				kf := s.pickAssetURL(prefix + "/agents/" + id + "_killfeed.png")
				if kf == nil && a.KillfeedPortrait != "" {
					kf = strPtr(a.KillfeedPortrait)
				}
				abs := map[string]AbilityAsset{}
				for _, ab := range a.Abilities {
					if ab.Slot == "" {
						continue
					}
					abIcon := s.pickAssetURL(prefix + "/abilities/" + id + "_" + slugify(ab.Slot) + ".png")
					if abIcon == nil && ab.DisplayIcon != "" {
						abIcon = strPtr(ab.DisplayIcon)
					}
					abs[ab.Slot] = AbilityAsset{
						Slot:        ab.Slot,
						DisplayName: ab.DisplayName,
						IconPath:    abIcon,
					}
				}
				entry := AgentAsset{
					UUID:          a.UUID,
					DisplayName:   a.DisplayName,
					DeveloperName: a.DeveloperName,
					Role:          roleName,
					RoleColor:     roleColor,
					RoleIconPath:  roleIcon,
					IconPath:      icon,
					KillfeedPath:  kf,
					Abilities:     abs,
				}
				meta.AgentsByUuid[strings.ToLower(a.UUID)] = entry
				if a.DeveloperName != "" {
					meta.AgentsByDev[strings.ToLower(a.DeveloperName)] = entry
				}
			}
		}
	}

	if raw, err := os.ReadFile(filepath.Join(dir, "weapons.json")); err == nil {
		var env struct {
			Data []struct {
				UUID           string `json:"uuid"`
				DisplayName    string `json:"displayName"`
				Category       string `json:"category"`
				AssetPath      string `json:"assetPath"`
				DisplayIcon    string `json:"displayIcon"`
				KillStreamIcon string `json:"killStreamIcon"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil {
			for _, w := range env.Data {
				if w.DisplayName == "" {
					continue
				}
				id := stableID(w.UUID, w.DisplayName)
				ks := s.pickAssetURL(prefix + "/weapons/" + id + "_killstream.png")
				if ks == nil && w.KillStreamIcon != "" {
					ks = strPtr(w.KillStreamIcon)
				}
				di := s.pickAssetURL(prefix + "/weapons/" + id + "_display.png")
				if di == nil && w.DisplayIcon != "" {
					di = strPtr(w.DisplayIcon)
				}
				meta.WeaponsByName[strings.ToLower(w.DisplayName)] = WeaponAsset{
					UUID:               w.UUID,
					DisplayName:        w.DisplayName,
					Category:           w.Category,
					AssetPath:          w.AssetPath,
					KillStreamIconPath: ks,
					DisplayIconPath:    di,
				}
			}
		}
	}
}

// StartBackgroundSync runs a non-blocking valorant-api.com version check after
// initialDelay (skipping if version.json was checked within minInterval) and
// repeats every minInterval until ctx is canceled. Failures are ignored so the
// app stays fail-stale offline.
func (s *Store) StartBackgroundSync(ctx context.Context, initialDelay, minInterval time.Duration) {
	if s == nil || s.paths.LocalAssetsDir == "" {
		return
	}
	if minInterval <= 0 {
		minInterval = 24 * time.Hour
	}
	go func() {
		if initialDelay > 0 {
			t := time.NewTimer(initialDelay)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		runOnce := func() {
			verFile := filepath.Join(s.paths.LocalAssetsDir, "version.json")
			if info, err := os.Stat(verFile); err == nil && time.Since(info.ModTime()) < minInterval && hasLocalAssetImages(s.paths.LocalAssetsDir) {
				return
			}
			syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			_, _ = s.SyncFromValorantAPI(syncCtx)
		}
		runOnce()
		ticker := time.NewTicker(minInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
}

// imagePayloadLooksValid rejects a response body that is not the image type the
// destination name promises. The syncer used to write whatever came back from a
// 200 into the .png, and a later run skipped the file because it existed.
func imagePayloadLooksValid(raw []byte, dest string) bool {
	switch {
	case strings.HasSuffix(dest, ".png"):
		return len(raw) > 8 && bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n"))
	case strings.HasSuffix(dest, ".webp"):
		return len(raw) > 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP"
	}
	return len(raw) > 0
}

func hasLocalAssetImages(localAssetsDir string) bool {
	check := func(sub, suffix string) bool {
		entries, err := os.ReadDir(filepath.Join(localAssetsDir, "images", sub))
		if err != nil {
			return false
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), suffix) {
				return true
			}
		}
		return false
	}
	return check("maps", "_display.png") && check("agents", "_icon.png") && check("weapons", "_killstream.png")
}

// downloadLocalAssetImages fetches minimap, agent, ability, and weapon PNGs
// into <LocalAssetsDir>/images/ so standalone desktop runs render complete
// artwork without any sibling workspace.
func downloadLocalAssetImages(ctx context.Context, client *http.Client, localAssetsDir string, mapsRaw, agentsRaw, weaponsRaw []byte) int {
	type job struct {
		url  string
		dest string
	}
	var jobs []job
	seenDest := map[string]bool{}
	imagesDir := filepath.Join(localAssetsDir, "images")
	enqueue := func(u, dest string) {
		if u != "" && !seenDest[dest] && !fileNonEmpty(dest) {
			seenDest[dest] = true
			jobs = append(jobs, job{url: u, dest: dest})
		}
	}

	if len(mapsRaw) > 0 {
		var env struct {
			Data []struct {
				UUID        string `json:"uuid"`
				DisplayName string `json:"displayName"`
				MapURL      string `json:"mapUrl"`
				DisplayIcon string `json:"displayIcon"`
			} `json:"data"`
		}
		if json.Unmarshal(mapsRaw, &env) == nil {
			for _, m := range env.Data {
				if m.MapURL == "" {
					continue
				}
				id := stableID(m.UUID, m.DisplayName)
				enqueue(m.DisplayIcon, filepath.Join(imagesDir, "maps", id+"_display.png"))
			}
		}
	}
	if len(agentsRaw) > 0 {
		var env struct {
			Data []struct {
				UUID             string `json:"uuid"`
				DisplayName      string `json:"displayName"`
				DisplayIcon      string `json:"displayIcon"`
				KillfeedPortrait string `json:"killfeedPortrait"`
				IsPlayableChar   bool   `json:"isPlayableCharacter"`
				Role             *struct {
					DisplayName string `json:"displayName"`
					DisplayIcon string `json:"displayIcon"`
				} `json:"role"`
				Abilities []struct {
					Slot        string `json:"slot"`
					DisplayIcon string `json:"displayIcon"`
				} `json:"abilities"`
			} `json:"data"`
		}
		if json.Unmarshal(agentsRaw, &env) == nil {
			for _, a := range env.Data {
				if !a.IsPlayableChar || a.UUID == "" {
					continue
				}
				id := stableID(a.UUID, a.DisplayName)
				enqueue(a.DisplayIcon, filepath.Join(imagesDir, "agents", id+"_icon.png"))
				enqueue(a.KillfeedPortrait, filepath.Join(imagesDir, "agents", id+"_killfeed.png"))
				if a.Role != nil && a.Role.DisplayIcon != "" {
					if rs := slugify(a.Role.DisplayName); rs != "" {
						enqueue(a.Role.DisplayIcon, filepath.Join(imagesDir, "roles", rs+".png"))
					}
				}
				for _, ab := range a.Abilities {
					if ab.Slot == "" {
						continue
					}
					enqueue(ab.DisplayIcon, filepath.Join(imagesDir, "abilities", id+"_"+slugify(ab.Slot)+".png"))
				}
			}
		}
	}
	if len(weaponsRaw) > 0 {
		var env struct {
			Data []struct {
				UUID           string `json:"uuid"`
				DisplayName    string `json:"displayName"`
				DisplayIcon    string `json:"displayIcon"`
				KillStreamIcon string `json:"killStreamIcon"`
			} `json:"data"`
		}
		if json.Unmarshal(weaponsRaw, &env) == nil {
			for _, w := range env.Data {
				if w.DisplayName == "" {
					continue
				}
				id := stableID(w.UUID, w.DisplayName)
				enqueue(w.KillStreamIcon, filepath.Join(imagesDir, "weapons", id+"_killstream.png"))
				enqueue(w.DisplayIcon, filepath.Join(imagesDir, "weapons", id+"_display.png"))
			}
		}
	}
	if len(jobs) == 0 {
		return 0
	}

	for _, sub := range []string{"maps", "agents", "abilities", "roles", "weapons"} {
		_ = os.MkdirAll(filepath.Join(imagesDir, sub), 0o755)
	}

	sem := make(chan struct{}, 10)
	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		downloaded int
	)
	for _, j := range jobs {
		j := j
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
			if err != nil {
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
			if err != nil || len(raw) == 0 {
				return
			}
			if !imagePayloadLooksValid(raw, j.dest) {
				// A 200 HTML error page or a truncated body used to be saved as
				// .png and then counted as artwork forever (the enqueue skips
				// existing files), so the map rendered empty with no fallback.
				return
			}
			if err := writeFileAtomic(j.dest, raw); err == nil {
				mu.Lock()
				downloaded++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return downloaded
}
