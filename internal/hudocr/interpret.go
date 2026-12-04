package hudocr

// Raw is one recognition result before any field interpretation. It keeps both
// the normalised text used for parsing and the decoder's original string so a
// later audit can tell whether post-processing hid a recognition error.
type Raw struct {
	// Text is the normalised ASCII candidate (NormalizeText output).
	Text string
	// Decoded is the decoder's output before NormalizeText, with classes
	// outside the HUD alphabet already treated as blank.
	Decoded string
	// Confidence is the mean probability of the emitted characters.
	Confidence float64
}

// Kind selects the HUD field rules applied by Interpret.
type Kind string

const (
	// KindHP is a player's health, 0..100.
	KindHP Kind = "hp"
	// KindShield is a player's shield, 0..50.
	KindShield Kind = "shield"
	// KindMoney is a player's credits, 0..9,000.
	KindMoney Kind = "money"
	// KindTimer is a round countdown, 0:00..9:59 (0..599 seconds).
	KindTimer Kind = "timer"
	// KindScore is one side of the top-bar score, 0..30.
	KindScore Kind = "score"
)

// Accepted ranges. Interpret rejects anything outside these bounds; a read
// that fails validation is "could not read", not a value to clamp or guess.
const (
	MaxHP           = 100
	MaxShield       = 50
	MaxMoney        = 9000
	MaxTimerSeconds = 9*60 + 59
	MaxScore        = 30
)

// Value is an interpreted HUD field. Number holds HP, shield, money or timer
// seconds. Left and Right hold the two sides of a KindScore result.
type Value struct {
	Kind   Kind
	Number int
	Left   int
	Right  int
}

// Interpret parses raw according to kind and returns a value only when the
// result is inside that field's valid range. ok is false for unparsable text,
// out-of-range values and unknown kinds; callers must treat that as a failed
// read, not interpolate or clamp it.
func Interpret(raw Raw, kind Kind) (Value, bool) {
	switch kind {
	case KindHP:
		number, ok := ParseNumber(raw.Text)
		if !ok || number < 0 || number > MaxHP {
			return Value{}, false
		}
		return Value{Kind: kind, Number: number}, true
	case KindShield:
		number, ok := ParseNumber(raw.Text)
		if !ok || number < 0 || number > MaxShield {
			return Value{}, false
		}
		return Value{Kind: kind, Number: number}, true
	case KindMoney:
		number, ok := ParseNumber(raw.Text)
		if !ok || number < 0 || number > MaxMoney {
			return Value{}, false
		}
		return Value{Kind: kind, Number: number}, true
	case KindTimer:
		seconds, ok := ParseTimer(raw.Text)
		if !ok || seconds < 0 || seconds > MaxTimerSeconds {
			return Value{}, false
		}
		return Value{Kind: kind, Number: seconds}, true
	case KindScore:
		left, right, ok := ParseScore(raw.Text)
		if !ok || left < 0 || left > MaxScore || right < 0 || right > MaxScore {
			return Value{}, false
		}
		return Value{Kind: kind, Left: left, Right: right}, true
	}
	return Value{}, false
}
