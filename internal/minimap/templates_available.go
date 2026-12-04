package minimap

import (
	"errors"
	"image"
	"sort"

	"github.com/sitne/vlreplay/internal/assets"
)

// LoadAgentIconsAvailable decodes the agent icons it can and reports the
// requested slugs that have no usable asset. A caller with a partial cache can
// build a detector for the icons it has and name the markers it will never find,
// instead of failing the whole analysis on the first missing file.
func LoadAgentIconsAvailable(store *assets.Store, slugs []string) (map[string]image.Image, []string, error) {
	if store == nil {
		return nil, nil, errors.New("minimap: nil asset store")
	}
	unique := make([]string, 0, len(slugs))
	seen := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		unique = append(unique, slug)
	}
	sort.Strings(unique)

	out := make(map[string]image.Image, len(unique))
	var missing []string
	for _, slug := range unique {
		keys := []string{
			"v2t/agents/" + slug + ".webp",
			"v2t/agents/" + slug + ".png",
			"v2t/agents/" + slug + "_killfeed.webp",
			"v2t/agents/" + slug + "_killfeed.png",
		}
		img, err := decodeFirst(store, keys)
		if err != nil {
			missing = append(missing, slug)
			continue
		}
		out[slug] = img
	}
	return out, missing, nil
}
