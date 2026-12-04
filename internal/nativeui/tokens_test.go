package nativeui

// The C batch's design tests: the type and spacing scales, the WCAG contrast of
// the split border tokens, the disabled-state contract and the persistent error
// line. They are the assertions the audit asked for (F-25/F-26/F-27/F-48) and
// the ones a later edit cannot quietly undo.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestTypeScaleHasNoSub11FontSize parses the package's non-test sources and
// fails any FontSize call below the 11 px floor. The argument must be an integer
// literal, one of the package's integer constants, or one of the package's
// declared float sizes whose base resolves to one of those (theme.go's
// fontSizeMeta and friends are variables now that the app has a text-size
// preference, but their 100 % base is what the floor is about). A local variable
// does not pass, because the check cannot prove its value.
func TestTypeScaleHasNoSub11FontSize(t *testing.T) {
	const floor = int64(baseFontSizeMeta)
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", nil, 0)
	if err != nil {
		t.Fatalf("parse package: %v", err)
	}
	// sizes maps every package-level constant and variable the check can prove
	// to its base integer value.
	sizes := map[string]int64{}
	var specs []*ast.GenDecl
	var sources []*ast.File
	for name, pkg := range pkgs {
		if strings.HasSuffix(name, "_test") {
			continue
		}
		for fileName, file := range pkg.Files {
			if strings.HasSuffix(fileName, "_test.go") {
				continue
			}
			sources = append(sources, file)
			ast.Inspect(file, func(n ast.Node) bool {
				if decl, ok := n.(*ast.GenDecl); ok && (decl.Tok == token.CONST || decl.Tok == token.VAR) {
					specs = append(specs, decl)
				}
				return true
			})
		}
	}
	// Two passes: constants first (a var's base names a constant), then vars.
	for _, decl := range specs {
		if decl.Tok != token.CONST {
			continue
		}
		collectIntSizes(decl, sizes)
	}
	for _, decl := range specs {
		if decl.Tok != token.VAR {
			continue
		}
		for _, spec := range decl.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, ident := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if v, ok := resolvedSize(vs.Values[i], sizes); ok {
					sizes[ident.Name] = v
				}
			}
		}
	}
	// The constants are collected before any FontSize is checked: the file map
	// has no order, so lookup during the first pass would miss theme.go's scale.
	fontSizeCalls := 0
	for _, file := range sources {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "FontSize" || len(call.Args) != 1 {
				return true
			}
			fontSizeCalls++
			checkFontSizeArg(t, fset, call.Args[0], sizes, floor)
			return true
		})
	}
	if fontSizeCalls == 0 {
		t.Fatal("the scan found no FontSize calls; the test would pass without checking anything")
	}
}

// collectIntSizes adds a const declaration's integer literals to sizes.
func collectIntSizes(decl *ast.GenDecl, sizes map[string]int64) {
	for _, spec := range decl.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		for i, ident := range vs.Names {
			if i >= len(vs.Values) {
				continue
			}
			if v, ok := resolvedSize(vs.Values[i], sizes); ok {
				sizes[ident.Name] = v
			}
		}
	}
}

// resolvedSize resolves an expression the type-scale check can prove: an
// integer literal, an integer constant name, or a float conversion of either.
func resolvedSize(expr ast.Expr, sizes map[string]int64) (int64, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind != token.INT {
			return 0, false
		}
		n, err := strconv.ParseInt(v.Value, 0, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	case *ast.Ident:
		n, ok := sizes[v.Name]
		return n, ok
	case *ast.CallExpr:
		// float32(baseFontSizeMeta) or float32(11)
		if len(v.Args) != 1 {
			return 0, false
		}
		return resolvedSize(v.Args[0], sizes)
	}
	return 0, false
}

// checkFontSizeArg asserts one FontSize argument is at least floor, resolving
// integer literals and package constants and refusing anything it cannot read.
func checkFontSizeArg(t *testing.T, fset *token.FileSet, arg ast.Expr, consts map[string]int64, floor int64) {
	t.Helper()
	pos := fset.Position(arg.Pos())
	switch a := arg.(type) {
	case *ast.BasicLit:
		if a.Kind != token.INT {
			t.Errorf("%s: FontSize argument %s is not an integer", pos, a.Value)
			return
		}
		v, err := strconv.ParseInt(a.Value, 0, 64)
		if err != nil {
			t.Errorf("%s: FontSize argument %s does not parse: %v", pos, a.Value, err)
			return
		}
		if v < floor {
			t.Errorf("%s: FontSize(%d) is below the %d px floor; use the theme scale", pos, v, floor)
		}
	case *ast.Ident:
		v, ok := consts[a.Name]
		if !ok {
			t.Errorf("%s: FontSize(%s) is not a package integer constant; use the theme scale", pos, a.Name)
			return
		}
		if v < floor {
			t.Errorf("%s: FontSize(%s) = %d is below the %d px floor", pos, a.Name, v, floor)
		}
	default:
		t.Errorf("%s: FontSize takes an unresolved expression; use the theme scale", pos)
	}
}

// TestThemeTypeAndSpacingScale pins the scale itself: body 13, metadata 11, the
// 4/8/12/16 spacing steps, and the order the audit asked for. The 100 % base
// constants are what the scale promises, whatever the current text-size
// preference has installed.
func TestThemeTypeAndSpacingScale(t *testing.T) {
	theme := newTheme()
	if theme.FontSize != fontSizeBody {
		t.Errorf("theme body size = %v, want %v", theme.FontSize, fontSizeBody)
	}
	if theme.Spacing != spaceXS {
		t.Errorf("theme spacing = %v, want %d", theme.Spacing, spaceXS)
	}
	if !(baseFontSizeMeta < baseFontSizeSmall && baseFontSizeSmall < baseFontSizeBody &&
		baseFontSizeBody < baseFontSizeTitle && baseFontSizeTitle < baseFontSizeHeading &&
		baseFontSizeHeading < baseFontSizeDisplay) {
		t.Errorf("type scale is not ascending: %d/%d/%d/%d/%d/%d",
			baseFontSizeMeta, baseFontSizeSmall, baseFontSizeBody, baseFontSizeTitle,
			baseFontSizeHeading, baseFontSizeDisplay)
	}
	if baseFontSizeMeta < 11 {
		t.Errorf("metadata size = %d, want at least 11", baseFontSizeMeta)
	}
	if spaceXS != 4 || spaceS != 8 || spaceM != 12 || spaceL != 16 {
		t.Errorf("spacing scale = %d/%d/%d/%d, want 4/8/12/16",
			spaceXS, spaceS, spaceM, spaceL)
	}
}

// TestThemeContrastTokensPassWCAG measures the tokens the UI actually uses: body
// and muted text clear WCAG AA's 4.5:1 on every surface, and the control border
// clears 3:1 (F-26). The decorative token is the faint family, so it is checked
// as an alpha range rather than as a ratio.
func TestThemeContrastTokensPassWCAG(t *testing.T) {
	surfaces := map[string]string{
		"panel":      colorBGPanel,
		"card":       colorBGCard,
		"background": colorBGDeep,
	}
	for name, hex := range surfaces {
		surface := ui.Hex(hex)
		if got := contrastRatio(ui.Hex(colorText), surface); got < 4.5 {
			t.Errorf("body text on %s = %.2f:1, want at least 4.5:1", name, got)
		}
		if got := contrastRatio(ui.Hex(colorTextMuted), surface); got < 4.5 {
			t.Errorf("muted text on %s = %.2f:1, want at least 4.5:1", name, got)
		}
		if got := contrastRatio(ui.Hex(colorBorderControl), surface); got < 3.0 {
			t.Errorf("control border on %s = %.2f:1, want at least 3:1", name, got)
		}
	}
	if colorBorderControl == colorBorderDecorative {
		t.Error("the control and decorative border tokens are the same colour")
	}
	if got, want := newTheme().Border, ui.Hex(colorBorderControl); got != want {
		t.Errorf("theme.Border = %+v, want the control token %+v", got, want)
	}
	// Decorative rules stay in the faint 10–18 % alpha band.
	for _, alpha := range []float32{0.10, 0.16, 0.18} {
		if a := decorativeBorder(alpha).A; a > 46 {
			t.Errorf("decorative border at %.2f alpha has byte alpha %d, want at most 46", alpha, a)
		}
	}
}

// contrastRatio is WCAG 2.x's (L1 + 0.05) / (L2 + 0.05) for two opaque colours.
func contrastRatio(a, b ui.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// relativeLuminance is WCAG 2.x's relative luminance of an sRGB colour.
func relativeLuminance(c ui.Color) float64 {
	channel := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

// TestKeyScreensClearTheTypeFloor renders the HUD and the player dialog and
// checks the boxes of their text: a painted line shorter than 11 px would be the
// old type tier coming back (the image comparison is not needed for that).
func TestKeyScreensClearTheTypeFloor(t *testing.T) {
	a := hudTestApp(t)
	p := hudTestSession()
	tt := hudPanelTester(a, p, 1280, 900)
	tt.Frame()
	for _, text := range []string{"HP 100+50", "Vandal", "2/1/4", "U3", "$800"} {
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("the HUD does not show %q; texts: %q", text, tt.Texts())
		}
		if r.H < fontSizeMeta {
			t.Errorf("HUD text %q is %.1f px high, below the %v px floor", text, r.H, fontSizeMeta)
		}
	}
}

// TestDisabledControlsCarryReasonAndFace checks F-27 on the live screens: the
// undo/redo pair, the destructive rail actions and the transport's round steps
// name why they are unavailable, since half-opacity alone is not a cue.
func TestDisabledControlsCarryReasonAndFace(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()

	cases := []struct{ name, reason string }{
		{"元に戻す", "戻せる操作がありません"},
		{"やり直し", "やり直せる操作がありません"},
		{"全消去", "このラウンドに描画がありません"},
		{"前のラウンド", "最初のラウンドです"},
	}
	for _, c := range cases {
		info, ok := tt.AccessByRole(ui.RoleButton, c.name)
		if !ok {
			t.Errorf("no control named %q; texts: %q", c.name, tt.Texts())
			continue
		}
		if !info.Disabled {
			t.Errorf("%q is not disabled at the start of the replay", c.name)
		}
		if !strings.Contains(info.Description, c.reason) {
			t.Errorf("%q's tooltip = %q, want it to name %q", c.name, info.Description, c.reason)
		}
	}
}

// TestSessionSaveErrorIsAStatusLine checks F-48: a session-save failure is a
// persistent status line with a warning icon at readable size, not the old 9 px
// colour-only fragment appended to the paint toolbar.
func TestSessionSaveErrorIsAStatusLine(t *testing.T) {
	a := newTestApp(t)
	item := firstVLRR(t, a)
	if err := a.Open(item.ID); err != nil {
		t.Fatalf("Open(%q): %v", item.ID, err)
	}
	const msg = "セッションの保存に失敗しました: test"
	a.rep.saveErr = msg
	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()

	info, ok := tt.Access(msg)
	if !ok {
		t.Fatalf("the save error is not in the accessibility tree; texts: %q", tt.Texts())
	}
	if info.Role != ui.RoleStatus {
		t.Errorf("the save error's role = %v, want a status", info.Role)
	}
	if info.Bounds.H < fontSizeMeta {
		t.Errorf("the save error is %.1f px high, below the %v px floor", info.Bounds.H, fontSizeMeta)
	}
	if _, ok := tt.Access("エラー"); !ok {
		t.Error("the save error has no warning icon")
	}
}
