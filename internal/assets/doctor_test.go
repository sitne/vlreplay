package assets

import (
	"strings"
	"testing"
)

func TestCalloutOverridesCatalogIntegrity(t *testing.T) {
	if len(calloutUVOverrides) == 0 {
		t.Fatal("calloutUVOverrides is empty")
	}
	for mapURL, regions := range calloutUVOverrides {
		if !strings.HasPrefix(mapURL, "/Game/Maps/") {
			t.Errorf("unexpected mapURL key %q", mapURL)
		}
		if len(regions) == 0 {
			t.Errorf("map %q has zero overrides", mapURL)
		}
		for key, uv := range regions {
			if !strings.Contains(key, "|") {
				t.Errorf("map %q key %q missing SuperRegion|Region separator", mapURL, key)
			}
			if uv[0] < 0 || uv[0] > 1 || uv[1] < 0 || uv[1] > 1 {
				t.Errorf("map %q key %q has out-of-range UV %v", mapURL, key, uv)
			}
		}
	}
}
