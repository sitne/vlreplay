package nativeui

// The app's one map picker, shared by the 取り込み tab's VOD analysis form and
// the 戦術ボード dialog's create row: both offer the maps the asset catalogue
// describes (with a standard competitive list as the fallback for a fresh
// install or a CI synthetic run), and both render them as one wrap of chips
// with the selection filled in the accent tint.
//
// The chips carry the map's asset key, which is what a selection stores; the
// display name is what a job records and a chip is labelled with.

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
)

// mapChoice is one entry of the map picker: the asset key (a mapsByUrl key when
// the catalogue is loaded, else a fallback slug) and the display name.
type mapChoice struct {
	key  string
	name string
}

// fallbackMaps lists standard VALORANT competitive maps when the local asset
// catalogue is absent (e.g. fresh install or CI synthetic run).
var fallbackMaps = []mapChoice{
	{"ascent", "Ascent"},
	{"bind", "Bind"},
	{"haven", "Haven"},
	{"split", "Split"},
	{"lotus", "Lotus"},
	{"sunset", "Sunset"},
	{"abyss", "Abyss"},
	{"pearl", "Pearl"},
	{"breeze", "Breeze"},
	{"icebox", "Icebox"},
	{"fracture", "Fracture"},
	{"corrode", "Corrode"},
}

// availableMaps is the map picker's entries: the catalogue's calibrated maps,
// else the fallback list.
func (a *App) availableMaps() []mapChoice {
	if a.meta != nil && len(a.meta.MapsByUrl) > 0 {
		urls := make([]string, 0, len(a.meta.MapsByUrl))
		for url := range a.meta.MapsByUrl {
			urls = append(urls, url)
		}
		sort.Strings(urls)
		byName := map[string]int{}
		hasLocal := map[string]bool{}
		out := make([]mapChoice, 0, len(urls))
		for _, url := range urls {
			m := a.meta.MapsByUrl[url]
			name := strings.TrimSpace(m.DisplayName)
			if name == "" || m.XMultiplier == 0 || m.YMultiplier == 0 {
				continue
			}
			low := strings.ToLower(name)
			if strings.Contains(low, "range") || strings.Contains(low, "basic training") {
				continue
			}
			localArt := m.DisplayIconPath != nil && strings.HasPrefix(*m.DisplayIconPath, "/assets/")
			if idx, exists := byName[low]; exists {
				if localArt && !hasLocal[low] {
					out[idx] = mapChoice{key: url, name: name}
					hasLocal[low] = true
				}
				continue
			}
			byName[low] = len(out)
			hasLocal[low] = localArt
			out = append(out, mapChoice{key: url, name: name})
		}
		if len(out) > 0 {
			sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
			return out
		}
	}
	return append([]mapChoice(nil), fallbackMaps...)
}

// mapChoiceRow renders the map picker: one chip per map, the entry whose key is
// selected filled with the accent tint (F-04's selected-control face). keyPrefix
// keeps two pickers' chip keys apart (MyGo panics on duplicate keys); onPick runs
// with the chosen entry and the caller stores its key.
func mapChoiceRow(c *ui.Context, keyPrefix string, maps []mapChoice, selected string, onPick func(mapChoice)) {
	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for _, m := range maps {
			btn := ui.Button(c.Key(keyPrefix+m.name), m.name).
				MinHeight(hitSize).Padding(4, 10)
			if m.key == selected {
				btn.Background(ui.Hex(colorAccent).Alpha(0.22)).
					Border(1, ui.Hex(colorAccent)).
					TextColor(ui.Hex(colorAccentStrong))
			}
			if btn.Clicked() {
				onPick(m)
				c.Invalidate()
			}
		}
	})
}

// mapChoiceName resolves a stored key back to the display name a job records as
// its map. An unknown key is passed through: replay.ResolveMapAsset also accepts
// a display name or a map URL, so a stale key still has one resolution path left.
func mapChoiceName(maps []mapChoice, key string) string {
	for _, m := range maps {
		if m.key == key {
			return m.name
		}
	}
	return key
}
