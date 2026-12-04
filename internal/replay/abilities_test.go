package replay

import "testing"

func TestAbilitiesCatalogIntegrity(t *testing.T) {
	if len(smokeDefaults) == 0 || len(wallSlugs) == 0 || len(trapSlugs) == 0 ||
		len(reconSlugs) == 0 || len(flashSlugs) == 0 || len(mollySlugs) == 0 {
		t.Fatal("embedded abilities.json missing one or more category sets")
	}
	for slug, def := range smokeDefaults {
		if slug == "" || def.radiusCm <= 0 || def.durMs <= 0 {
			t.Errorf("invalid smoke default %q: %+v", slug, def)
		}
	}
	if cls := classifyUtility("dark-cover", "circle"); cls.category != CategorySmoke || cls.defaultRadiusCm != 400 {
		t.Errorf("classifyUtility(dark-cover) = %+v, want smoke 400cm", cls)
	}
	if cls := classifyUtility("recon-bolt", "circle"); cls.category != CategoryRecon || !cls.losOccluded {
		t.Errorf("classifyUtility(recon-bolt) = %+v, want recon losOccluded", cls)
	}
}
