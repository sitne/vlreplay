package replay

import (
	"encoding/json"
	"testing"
)

func TestAbilitiesCatalogIntegrity(t *testing.T) {
	var cat abilityCatalogFile
	if err := json.Unmarshal(abilitiesCatalogJSON, &cat); err != nil {
		t.Fatalf("decode abilities.json: %v", err)
	}
	if cat.Version <= 0 {
		t.Fatalf("abilities.json version = %d, want positive", cat.Version)
	}

	seen := make(map[string]string, len(cat.Smokes))
	for slug, def := range cat.Smokes {
		if slug == "" || def.RadiusCm <= 0 || def.DurMs <= 0 {
			t.Errorf("invalid smoke default %q: %+v", slug, def)
		}
		if previous, ok := seen[slug]; ok {
			t.Errorf("slug %q appears in both %s and smokes", slug, previous)
		}
		seen[slug] = "smokes"
	}

	categories := []struct {
		name     string
		slugs    []string
		category string
		radius   bool
	}{
		{"walls", cat.Walls, CategoryWall, false},
		{"traps", cat.Traps, CategoryTrap, true},
		{"recons", cat.Recons, CategoryRecon, true},
		{"flashes", cat.Flashes, CategoryFlash, true},
		{"mollies", cat.Mollies, CategoryMolly, true},
	}
	for _, group := range categories {
		if len(group.slugs) == 0 {
			t.Errorf("abilities.json has no %s", group.name)
			continue
		}
		for _, slug := range group.slugs {
			if slug == "" {
				t.Errorf("%s contains an empty slug", group.name)
				continue
			}
			if previous, ok := seen[slug]; ok {
				t.Errorf("slug %q appears in both %s and %s", slug, previous, group.name)
			}
			seen[slug] = group.name
			class := classifyUtility(slug, "")
			if class.category != group.category {
				t.Errorf("classifyUtility(%q) category = %q, want %q", slug, class.category, group.category)
			}
			if class.defaultDurMs <= 0 {
				t.Errorf("classifyUtility(%q) duration = %d, want positive", slug, class.defaultDurMs)
			}
			if group.radius && class.defaultRadiusCm <= 0 {
				t.Errorf("classifyUtility(%q) radius = %v, want positive", slug, class.defaultRadiusCm)
			}
		}
	}

	if class := classifyUtility("dark-cover", "circle"); class.category != CategorySmoke ||
		class.defaultRadiusCm != cat.Smokes["dark-cover"].RadiusCm ||
		class.defaultDurMs != cat.Smokes["dark-cover"].DurMs {
		t.Errorf("classifyUtility(dark-cover) = %+v, want the catalog smoke", class)
	}
	if class := classifyUtility("recon-bolt", "circle"); class.category != CategoryRecon || !class.losOccluded {
		t.Errorf("classifyUtility(recon-bolt) = %+v, want recon losOccluded", class)
	}
}

func TestSmokeDurationRangeMs(t *testing.T) {
	minMs, maxMs := SmokeDurationRangeMs()
	if minMs != 7_000 || maxMs != 19_250 {
		t.Fatalf("SmokeDurationRangeMs() = %d..%d, want 7000..19250", minMs, maxMs)
	}
	for slug, def := range smokeDefaults {
		if def.durMs < minMs || def.durMs > maxMs {
			t.Errorf("smoke %q duration %d is outside %d..%d", slug, def.durMs, minMs, maxMs)
		}
	}
}
