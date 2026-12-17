package tactical

import (
	"testing"

	"github.com/sitne/vlreplay/internal/session"
)

func TestStratBoardTokensAndSteps(t *testing.T) {
	b := NewStratBoard("Ascent A Execute", "ascent", "Ascent", SideAttack)
	if len(b.Steps) != 1 || b.Steps[0].Name != "Step 1" {
		t.Fatalf("initial steps = %+v", b.Steps)
	}
	tok := b.Steps[0].AddToken(BoardToken{Kind: TokenAgent, Team: "attacker", Label: "Jett", X: 100, Y: 200})
	smoke := b.Steps[0].AddToken(BoardToken{Kind: TokenSmoke, X: 300, Y: 400})
	if smoke.RadiusCm != DefaultSmokeRadiusCm {
		t.Fatalf("smoke radius = %v, want %v", smoke.RadiusCm, DefaultSmokeRadiusCm)
	}

	identity := func(x, y float64) (float64, float64) { return x, y }
	if idx := HitTestTokens(b.Steps[0].Tokens, identity, 305, 405, DefaultTokenHitDIP); idx != 1 {
		t.Fatalf("HitTestTokens = %d, want 1", idx)
	}
	if !b.Steps[0].MoveToken(tok.ID, 150, 250) {
		t.Fatal("MoveToken failed")
	}
	if b.Steps[0].Tokens[0].X != 150 || b.Steps[0].Tokens[0].Y != 250 {
		t.Fatalf("moved token = %+v", b.Steps[0].Tokens[0])
	}

	// Clone step 0 into step 1 with deep copy of annotations and tokens.
	b.Steps[0].Annotations = append(b.Steps[0].Annotations, session.TacticalAnnotation{
		ID: "a1", Kind: KindArrow, Color: "#facc15", Points: [][2]float64{{0, 0}, {50, 50}},
	})
	idx := b.AddStep("Post-Plant", 0)
	if idx != 1 || len(b.Steps[1].Tokens) != 2 || len(b.Steps[1].Annotations) != 1 {
		t.Fatalf("cloned step = %+v", b.Steps[1])
	}
	// Mutating step 1 must not mutate step 0.
	b.Steps[1].DeleteToken(tok.ID)
	if len(b.Steps[0].Tokens) != 2 || len(b.Steps[1].Tokens) != 1 {
		t.Fatalf("step isolation broken: s0=%d s1=%d", len(b.Steps[0].Tokens), len(b.Steps[1].Tokens))
	}
	if !b.DeleteStep(1) || b.DeleteStep(0) {
		t.Fatal("DeleteStep should delete step 1 and refuse deleting the last step")
	}
}

func TestBoardStoreRoundTrip(t *testing.T) {
	store := NewBoardStore(t.TempDir())
	b := NewStratBoard("Lotus C Split", "lotus", "Lotus", SideAttack)
	b.Steps[0].AddToken(BoardToken{Kind: TokenAgent, Team: "attacker", Label: "Omen", X: 10, Y: 20})
	b.Steps[0].AddToken(BoardToken{Kind: TokenSpike, X: 30, Y: 40})

	if err := store.Save(b); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := store.Load(b.ID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Title != "Lotus C Split" || len(loaded.Steps[0].Tokens) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	list, err := store.List()
	if err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("List = %+v, err=%v", list, err)
	}
	if err := store.Delete(b.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	list, _ = store.List()
	if len(list) != 0 {
		t.Fatalf("expected empty list after Delete, got %+v", list)
	}
}

func TestResolveAbilitySpecAndTwoPointTokens(t *testing.T) {
	viperWall := ResolveAbilitySpec("Viper", "Ability2", "Toxic Screen")
	if viperWall.Shape != ShapeWall || viperWall.Kind != TokenWall {
		t.Fatalf("viper wall spec = %+v, want wall", viperWall)
	}
	omenSmoke := ResolveAbilitySpec("Omen", "Ability2", "Dark Cover")
	if omenSmoke.Shape != ShapeCircle || omenSmoke.Kind != TokenSmoke || omenSmoke.RadiusCm != 410 {
		t.Fatalf("omen smoke spec = %+v, want 410cm circle smoke", omenSmoke)
	}
	skyeFlash := ResolveAbilitySpec("Skye", "Ability2", "Guiding Light")
	if skyeFlash.Shape != ShapeCone || skyeFlash.Kind != TokenFlash {
		t.Fatalf("skye flash spec = %+v, want cone flash", skyeFlash)
	}

	b := NewStratBoard("Bind Execute", "bind", "Bind", SideAttack)
	wall := b.Steps[0].AddToken(BoardToken{
		Kind:  TokenWall,
		Shape: ShapeWall,
		X:     100, Y: 100,
		EndX: 300, EndY: 100,
	})
	identity := func(x, y float64) (float64, float64) { return x, y }
	// Hit near midpoint of the wall segment.
	if idx := HitTestTokens(b.Steps[0].Tokens, identity, 200, 108, DefaultTokenHitDIP); idx != 0 {
		t.Fatalf("HitTestTokens on wall midpoint = %d, want 0", idx)
	}
	// Moving a wall translates both endpoints together.
	if !b.Steps[0].MoveToken(wall.ID, 150, 200) {
		t.Fatal("MoveToken(wall) failed")
	}
	moved := b.Steps[0].Tokens[0]
	if moved.X != 150 || moved.Y != 200 || moved.EndX != 350 || moved.EndY != 200 {
		t.Fatalf("moved wall = %+v, want (150,200)->(350,200)", moved)
	}
}

func TestResolveAbilitySpecUsesActorCatalogRadii(t *testing.T) {
	cases := []struct {
		agent, slot, name string
		wantRadius        float64
		wantLOS           bool
	}{
		{"Sova", "Ability2", "Recon Bolt", 2900, true},
		{"Fade", "Ability2", "Haunt", 2500, true},
		{"KAY/O", "Ability2", "ZERO/point", 1500, false},
		{"Killjoy", "Ultimate", "Lockdown", 3250, false},
		{"Omen", "Ability2", "Dark Cover", 410, false},
	}
	for _, tc := range cases {
		got := ResolveAbilitySpec(tc.agent, tc.slot, tc.name)
		if got.RadiusCm != tc.wantRadius || got.LOSOccluded != tc.wantLOS {
			t.Fatalf("ResolveAbilitySpec(%s, %s) = {RadiusCm:%v LOS:%v}, want {RadiusCm:%v LOS:%v}",
				tc.agent, tc.name, got.RadiusCm, got.LOSOccluded, tc.wantRadius, tc.wantLOS)
		}
	}
}

// An agent's whole kit shares the agent's colour, and the name lookup tolerates
// punctuation so KAY/O finds the same entry as "KAYO".
func TestAgentColorSharedByAgentAndKit(t *testing.T) {
	omen := AgentColor("Omen")
	if omen == "" || omen != AgentColor("omen") {
		t.Fatalf("AgentColor(Omen) = %q, want a stable non-empty colour", omen)
	}
	for _, tc := range []struct{ slot, name string }{
		{"Ability1", "Paranoia"},
		{"Ability2", "Dark Cover"},
		{"Grenade", "Shrouded Step"},
		{"Ultimate", "From the Shadows"},
	} {
		if got := ResolveAbilitySpec("Omen", tc.slot, tc.name).Color; got != omen {
			t.Errorf("ResolveAbilitySpec(Omen, %s, %s).Color = %q, want %q", tc.slot, tc.name, got, omen)
		}
	}
	if AgentColor("KAY/O") != AgentColor("KAYO") {
		t.Errorf("KAY/O and KAYO must resolve to the same agent colour")
	}
	if AgentColor("Unknown Agent") == "" {
		t.Error("unknown agents must still get a fallback colour")
	}
}

func TestTokenColorChoicesOfferMoreThanFour(t *testing.T) {
	if got := len(TokenColorChoices()); got <= 4 {
		t.Fatalf("TokenColorChoices() = %d colours, want a visual palette larger than four", got)
	}
}
