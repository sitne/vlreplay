package tactical

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sitne/vlreplay/internal/session"
	"github.com/sitne/vlreplay/internal/theme"
)

// Board token kinds placed on a tactical strat board.
const (
	TokenAgent   = "agent"
	TokenSmoke   = "smoke"
	TokenMolly   = "molly"
	TokenFlash   = "flash"
	TokenSpike   = "spike"
	TokenWall    = "wall"
	TokenCone    = "cone"
	TokenAbility = "ability"
)

// Default radii in VALORANT world centimetres for area utility tokens.
const (
	DefaultSmokeRadiusCm = 450.0
	DefaultMollyRadiusCm = 400.0
	DefaultTokenHitDIP   = 18.0
)

// Strat board side tags.
const (
	SideAttack  = "attack"
	SideDefense = "defense"
	SideBoth    = "both"
)

// BoardToken is one movable tactical piece placed on a StratStep in world cm.
type BoardToken struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"` // agent | smoke | molly | flash | spike | wall | cone | ability
	Team        string  `json:"team,omitempty"`
	Label       string  `json:"label,omitempty"`
	AgentID     string  `json:"agentId,omitempty"`
	AbilitySlot string  `json:"abilitySlot,omitempty"`
	AbilityName string  `json:"abilityName,omitempty"`
	Shape       string  `json:"shape,omitempty"` // point | circle | wall | cone
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	EndX        float64 `json:"endX,omitempty"`
	EndY        float64 `json:"endY,omitempty"`
	RadiusCm    float64 `json:"radiusCm,omitempty"`
	Color       string  `json:"color,omitempty"`
	ShowRange   *bool   `json:"showRange,omitempty"`
	LOSOccluded bool    `json:"losOccluded,omitempty"`
}

func (tok BoardToken) RangeVisible() bool {
	if tok.ShowRange != nil {
		return *tok.ShowRange
	}
	return tok.Shape == ShapeCircle || tok.Shape == ShapeCone ||
		tok.Kind == TokenSmoke || tok.Kind == TokenMolly || tok.Kind == TokenCone
}

// IsTwoPoint reports whether the token is defined by a start and end world point
// (e.g. a Viper/Harbor/Sage wall or directional flash/recon cone).
func (tok BoardToken) IsTwoPoint() bool {
	return tok.Shape == ShapeWall || tok.Shape == ShapeCone ||
		tok.Kind == TokenWall || tok.Kind == TokenCone
}

// StratStep is one phase/frame of a strat board (e.g. Default, Execute, Post-Plant).
type StratStep struct {
	ID          string                       `json:"id"`
	Name        string                       `json:"name"`
	Notes       string                       `json:"notes,omitempty"`
	Tokens      []BoardToken                 `json:"tokens"`
	Annotations []session.TacticalAnnotation `json:"annotations"`
}

// StratBoard is a standalone, replay-independent tactical playbook for one map.
type StratBoard struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	MapKey      string      `json:"mapKey"`
	MapName     string      `json:"mapName"`
	Side        string      `json:"side,omitempty"`
	MapTheme    string      `json:"mapTheme,omitempty"`
	AttackComp  []string    `json:"attackComp,omitempty"`
	DefenseComp []string    `json:"defenseComp,omitempty"`
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
	Steps       []StratStep `json:"steps"`
}

// StratBoardSummary is lightweight metadata for listing saved strat boards.
type StratBoardSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	MapKey    string    `json:"mapKey"`
	MapName   string    `json:"mapName"`
	Side      string    `json:"side,omitempty"`
	StepCount int       `json:"stepCount"`
	UpdatedAt time.Time `json:"updatedAt"`
}

var boardIDSeq atomic.Uint64

// NewBoardID generates a unique sortable identifier with prefix.
func NewBoardID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" +
		strconv.FormatUint(boardIDSeq.Add(1), 36)
}

// NewStratBoard creates a new strat board with one empty initial step.
func NewStratBoard(title, mapKey, mapName, side string) *StratBoard {
	now := time.Now().UTC()
	title = strings.TrimSpace(title)
	if title == "" {
		if mapName != "" {
			title = mapName + " 戦術ボード"
		} else {
			title = "新規戦術ボード"
		}
	}
	b := &StratBoard{
		ID:        NewBoardID("board"),
		Title:     title,
		MapKey:    strings.TrimSpace(mapKey),
		MapName:   strings.TrimSpace(mapName),
		Side:      normalizeSide(side),
		CreatedAt: now,
		UpdatedAt: now,
		Steps: []StratStep{
			{
				ID:          NewBoardID("step"),
				Name:        "Step 1",
				Tokens:      []BoardToken{},
				Annotations: []session.TacticalAnnotation{},
			},
		},
	}
	NormalizeBoard(b)
	return b
}

// NormalizeBoard repairs missing IDs, ensures at least one step exists,
// normalizes every token's defaults, and normalizes all v2 annotations.
func NormalizeBoard(b *StratBoard) {
	if b == nil {
		return
	}
	if strings.TrimSpace(b.ID) == "" {
		b.ID = NewBoardID("board")
	}
	if strings.TrimSpace(b.Title) == "" {
		b.Title = "戦術ボード"
	}
	b.Side = normalizeSide(b.Side)
	if len(b.Steps) == 0 {
		b.Steps = []StratStep{{
			ID:          NewBoardID("step"),
			Name:        "Step 1",
			Tokens:      []BoardToken{},
			Annotations: []session.TacticalAnnotation{},
		}}
	}
	for i := range b.Steps {
		step := &b.Steps[i]
		if strings.TrimSpace(step.ID) == "" {
			step.ID = NewBoardID("step")
		}
		if strings.TrimSpace(step.Name) == "" {
			step.Name = fmt.Sprintf("Step %d", i+1)
		}
		if step.Tokens == nil {
			step.Tokens = []BoardToken{}
		}
		for j := range step.Tokens {
			normalizeToken(&step.Tokens[j])
		}
		if step.Annotations == nil {
			step.Annotations = []session.TacticalAnnotation{}
		}
		for j := range step.Annotations {
			session.NormalizeAnnotation(&step.Annotations[j])
		}
	}
}

func normalizeSide(side string) string {
	switch strings.ToLower(strings.TrimSpace(side)) {
	case SideAttack:
		return SideAttack
	case SideDefense:
		return SideDefense
	default:
		return SideBoth
	}
}

func normalizeToken(tok *BoardToken) {
	if strings.TrimSpace(tok.ID) == "" {
		tok.ID = NewBoardID("tok")
	}
	switch tok.Kind {
	case TokenAgent, TokenSmoke, TokenMolly, TokenFlash, TokenSpike, TokenWall, TokenCone, TokenAbility:
	default:
		tok.Kind = TokenAgent
	}
	if tok.Shape == "" {
		switch tok.Kind {
		case TokenSmoke, TokenMolly:
			tok.Shape = ShapeCircle
		case TokenWall:
			tok.Shape = ShapeWall
		case TokenCone:
			tok.Shape = ShapeCone
		default:
			tok.Shape = ShapePoint
		}
	}
	if tok.Kind == TokenSmoke && tok.RadiusCm <= 0 {
		tok.RadiusCm = DefaultSmokeRadiusCm
	}
	if tok.Kind == TokenMolly && tok.RadiusCm <= 0 {
		tok.RadiusCm = DefaultMollyRadiusCm
	}
	if tok.Color == "" {
		if tok.Kind == TokenAgent {
			if col, ok := lookupAgentColor(tok.Label); ok {
				tok.Color = col
			}
		}
		if tok.Color == "" {
			tok.Color = DefaultTokenColor(tok.Kind, tok.Team)
		}
	}
}

// DefaultTokenColor returns the War Room / VALORANT default colour for a token.
func DefaultTokenColor(kind, team string) string {
	switch kind {
	case TokenSmoke:
		return "#94a3b8"
	case TokenMolly:
		return "#f97316"
	case TokenFlash:
		return "#fde047"
	case TokenSpike:
		return "#ef4444"
	case TokenWall:
		return "#22c55e"
	case TokenCone:
		return "#818cf8"
	case TokenAbility:
		return "#a78bfa"
	default:
		if team == "attacker" {
			return theme.Attacker
		}
		return theme.Defender
	}
}

// AddToken appends a normalized token to the step and returns it.
func (s *StratStep) AddToken(tok BoardToken) BoardToken {
	normalizeToken(&tok)
	s.Tokens = append(s.Tokens, tok)
	return tok
}

// MoveToken updates the world position of the token with id. For two-point
// tokens (walls / directional cones), both endpoints translate together.
func (s *StratStep) MoveToken(id string, wx, wy float64) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			if s.Tokens[i].IsTwoPoint() {
				dx := wx - s.Tokens[i].X
				dy := wy - s.Tokens[i].Y
				s.Tokens[i].X = wx
				s.Tokens[i].Y = wy
				s.Tokens[i].EndX += dx
				s.Tokens[i].EndY += dy
			} else {
				s.Tokens[i].X = wx
				s.Tokens[i].Y = wy
			}
			return true
		}
	}
	return false
}

// DeleteToken removes the token with id from the step.
func (s *StratStep) DeleteToken(id string) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			s.Tokens = append(s.Tokens[:i], s.Tokens[i+1:]...)
			return true
		}
	}
	return false
}

// HitTestTokens returns the index of the topmost token within radiusDIP of
// canvas point (x, y), or -1 if none hits. Two-point wall/cone tokens test
// distance to the line segment between their projected endpoints.
func HitTestTokens(
	tokens []BoardToken,
	project func(wx, wy float64) (float64, float64),
	x, y, radiusDIP float64,
) int {
	if project == nil || radiusDIP <= 0 {
		return -1
	}
	for i := len(tokens) - 1; i >= 0; i-- {
		tok := tokens[i]
		tx, ty := project(tok.X, tok.Y)
		if tok.IsTwoPoint() {
			ex, ey := project(tok.EndX, tok.EndY)
			if DistToSegment(x, y, tx, ty, ex, ey) <= radiusDIP {
				return i
			}
			continue
		}
		if math.Hypot(x-tx, y-ty) <= radiusDIP {
			return i
		}
	}
	return -1
}

// AddStep appends a new step to the board and returns its index. When
// cloneFrom is a valid step index, its tokens and annotations are deep-copied
// into the new step so coaches can build multi-phase executes smoothly.
func (b *StratBoard) AddStep(name string, cloneFrom int) int {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fmt.Sprintf("Step %d", len(b.Steps)+1)
	}
	step := StratStep{
		ID:          NewBoardID("step"),
		Name:        name,
		Tokens:      []BoardToken{},
		Annotations: []session.TacticalAnnotation{},
	}
	if cloneFrom >= 0 && cloneFrom < len(b.Steps) {
		src := b.Steps[cloneFrom]
		step.Tokens = CloneTokens(src.Tokens)
		step.Annotations = make([]session.TacticalAnnotation, len(src.Annotations))
		for i, a := range src.Annotations {
			cp := a
			if a.Points != nil {
				cp.Points = append([][2]float64(nil), a.Points...)
			}
			if a.Style != nil {
				st := *a.Style
				cp.Style = &st
			}
			step.Annotations[i] = cp
		}
	}
	b.Steps = append(b.Steps, step)
	b.UpdatedAt = time.Now().UTC()
	return len(b.Steps) - 1
}

// DeleteStep removes step idx when at least two steps exist.
func (b *StratBoard) DeleteStep(idx int) bool {
	if len(b.Steps) <= 1 || idx < 0 || idx >= len(b.Steps) {
		return false
	}
	b.Steps = append(b.Steps[:idx], b.Steps[idx+1:]...)
	b.UpdatedAt = time.Now().UTC()
	return true
}

func CloneTokens(src []BoardToken) []BoardToken {
	if src == nil {
		return nil
	}
	out := make([]BoardToken, len(src))
	for i, tok := range src {
		cp := tok
		if tok.ShowRange != nil {
			v := *tok.ShowRange
			cp.ShowRange = &v
		}
		out[i] = cp
	}
	return out
}

func (s *StratStep) FindToken(id string) *BoardToken {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			return &s.Tokens[i]
		}
	}
	return nil
}

func (s *StratStep) MoveTokenBy(id string, dx, dy float64) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			s.Tokens[i].X += dx
			s.Tokens[i].Y += dy
			if s.Tokens[i].IsTwoPoint() {
				s.Tokens[i].EndX += dx
				s.Tokens[i].EndY += dy
			}
			return true
		}
	}
	return false
}

func (s *StratStep) MoveTokenStart(id string, wx, wy float64) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			s.Tokens[i].X = wx
			s.Tokens[i].Y = wy
			return true
		}
	}
	return false
}

func (s *StratStep) MoveTokenEnd(id string, wx, wy float64) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			s.Tokens[i].EndX = wx
			s.Tokens[i].EndY = wy
			return true
		}
	}
	return false
}

func (s *StratStep) BringTokenToFront(id string) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			if i == len(s.Tokens)-1 {
				return false
			}
			tok := s.Tokens[i]
			copy(s.Tokens[i:], s.Tokens[i+1:])
			s.Tokens[len(s.Tokens)-1] = tok
			return true
		}
	}
	return false
}

func (s *StratStep) SendTokenToBack(id string) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			if i == 0 {
				return false
			}
			tok := s.Tokens[i]
			copy(s.Tokens[1:i+1], s.Tokens[:i])
			s.Tokens[0] = tok
			return true
		}
	}
	return false
}

func (s *StratStep) MoveTokenForward(id string) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			if i >= len(s.Tokens)-1 {
				return false
			}
			s.Tokens[i], s.Tokens[i+1] = s.Tokens[i+1], s.Tokens[i]
			return true
		}
	}
	return false
}

func (s *StratStep) MoveTokenBackward(id string) bool {
	for i := range s.Tokens {
		if s.Tokens[i].ID == id {
			if i <= 0 {
				return false
			}
			s.Tokens[i], s.Tokens[i-1] = s.Tokens[i-1], s.Tokens[i]
			return true
		}
	}
	return false
}

func (s *StratStep) SetTokenShowRange(id string, show bool) bool {
	tok := s.FindToken(id)
	if tok == nil {
		return false
	}
	v := show
	tok.ShowRange = &v
	return true
}

func (s *StratStep) SetTokenColor(id, color string) bool {
	tok := s.FindToken(id)
	if tok == nil || strings.TrimSpace(color) == "" {
		return false
	}
	tok.Color = strings.TrimSpace(color)
	return true
}

func (s *StratStep) SetTokenTeam(id, team string) bool {
	tok := s.FindToken(id)
	if tok == nil {
		return false
	}
	tok.Team = team
	return true
}

func (s *StratStep) DuplicateTokens(ids []string, offsetCm float64) []string {
	if len(ids) == 0 {
		return nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var added []string
	origLen := len(s.Tokens)
	for i := 0; i < origLen; i++ {
		tok := s.Tokens[i]
		if !want[tok.ID] {
			continue
		}
		cp := tok
		cp.ID = NewBoardID("tok")
		if tok.ShowRange != nil {
			v := *tok.ShowRange
			cp.ShowRange = &v
		}
		cp.X += offsetCm
		cp.Y += offsetCm
		if cp.IsTwoPoint() {
			cp.EndX += offsetCm
			cp.EndY += offsetCm
		}
		s.Tokens = append(s.Tokens, cp)
		added = append(added, cp.ID)
	}
	return added
}

func HitTestTokenHandle(
	tokens []BoardToken,
	selectedID string,
	project func(wx, wy float64) (float64, float64),
	x, y, radiusDIP float64,
) (int, int) {
	if project == nil || selectedID == "" || radiusDIP <= 0 {
		return -1, 0
	}
	for i := len(tokens) - 1; i >= 0; i-- {
		tok := tokens[i]
		if tok.ID != selectedID || !tok.IsTwoPoint() {
			continue
		}
		sx, sy := project(tok.X, tok.Y)
		ex, ey := project(tok.EndX, tok.EndY)
		if math.Hypot(x-ex, y-ey) <= radiusDIP {
			return i, 2
		}
		if math.Hypot(x-sx, y-sy) <= radiusDIP {
			return i, 1
		}
	}
	return -1, 0
}

func HitTestTokensInRect(
	tokens []BoardToken,
	project func(wx, wy float64) (float64, float64),
	minX, minY, maxX, maxY float64,
) []string {
	if project == nil {
		return nil
	}
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	var out []string
	for _, tok := range tokens {
		tx, ty := project(tok.X, tok.Y)
		in := tx >= minX && tx <= maxX && ty >= minY && ty <= maxY
		if !in && tok.IsTwoPoint() {
			ex, ey := project(tok.EndX, tok.EndY)
			mx, my := (tx+ex)/2, (ty+ey)/2
			in = (ex >= minX && ex <= maxX && ey >= minY && ey <= maxY) ||
				(mx >= minX && mx <= maxX && my >= minY && my <= maxY)
		}
		if in {
			out = append(out, tok.ID)
		}
	}
	return out
}

func (b *StratBoard) MoveStep(from, to int) bool {
	if from < 0 || from >= len(b.Steps) || to < 0 || to >= len(b.Steps) || from == to {
		return false
	}
	step := b.Steps[from]
	if from < to {
		copy(b.Steps[from:to], b.Steps[from+1:to+1])
	} else {
		copy(b.Steps[to+1:from+1], b.Steps[to:from])
	}
	b.Steps[to] = step
	b.UpdatedAt = time.Now().UTC()
	return true
}
