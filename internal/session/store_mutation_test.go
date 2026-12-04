package session

import "testing"

// TestSessionNormalizationAndPathGuards pins IconScales <= 0 fallback and
// invalid replay ID rejection.
func TestSessionNormalizationAndPathGuards(t *testing.T) {
	s := SessionData{
		IconScales: IconScales{Player: 0, Ability: -0.5},
	}
	normalizeSession("r1", &s)
	if s.IconScales.Player != 1 || s.IconScales.Ability != 1 {
		t.Fatalf("normalize IconScales(<=0) = %+v, want {1, 1}", s.IconScales)
	}

	s2 := SessionData{
		IconScales: IconScales{Player: 1.4, Ability: 0.8},
	}
	normalizeSession("r2", &s2)
	if s2.IconScales.Player != 1.4 || s2.IconScales.Ability != 0.8 {
		t.Fatalf("normalize IconScales(>0) = %+v, want {1.4, 0.8}", s2.IconScales)
	}

	store := NewStore(t.TempDir())
	if _, err := store.Get("../escape"); err == nil {
		t.Error("Store.Get allowed traversal ID")
	}
}
