package hudocr

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	timerClockRE = regexp.MustCompile(`^(\d{1,2})[:.](\d{2})$`)
	timerDecimal = regexp.MustCompile(`^(\d{1,2})\.(\d{1,2})$`)
	scoreRE      = regexp.MustCompile(`(?:^|[^0-9])(\d{1,2})\s*[-–—]\s*(\d{1,2})(?:$|[^0-9])`)
)

// NormalizeText turns raw recognition output into the ASCII subset HUD fields
// use. Full-width digits and punctuation are folded to ASCII, lowercase Latin
// becomes uppercase, runs of whitespace collapse to one space, and characters
// outside "0-9 A-Z : / , . - space" are dropped. Commas are kept so
// ParseNumber can interpret "9,900" as a grouped number.
func NormalizeText(text string) string {
	var out strings.Builder
	lastSpace := false
	for _, r := range text {
		r = foldRune(r)
		switch {
		case r == ' ':
			if out.Len() == 0 || lastSpace {
				continue
			}
			lastSpace = true
		case r >= '0' && r <= '9',
			r >= 'A' && r <= 'Z',
			r == ':', r == '/', r == ',', r == '.', r == '-':
			lastSpace = false
		default:
			continue
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

// foldRune maps full-width forms and lowercase Latin to the ASCII range.
func foldRune(r rune) rune {
	switch {
	case r >= '\uFF10' && r <= '\uFF19': // full-width digits
		return '0' + (r - '\uFF10')
	case r >= '\uFF21' && r <= '\uFF3A': // full-width uppercase
		return 'A' + (r - '\uFF21')
	case r >= '\uFF41' && r <= '\uFF5A': // full-width lowercase
		return 'A' + (r - '\uFF41')
	case r >= 'a' && r <= 'z':
		return r - 'a' + 'A'
	}
	switch r {
	case '\uFF1A', ';': // ： and a colon misread as a semicolon
		return ':'
	case '\uFF0F', '\uFF3C': // ／ ＼
		return '/'
	case '\uFF0C': // ，
		return ','
	case '\uFF0E': // ．
		return '.'
	case '\uFF0D', '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2212':
		return '-'
	case '\u3000': // ideographic space
		return ' '
	case '\t', '\n', '\r':
		return ' '
	}
	return r
}

// ParseNumber parses an integer HUD field such as HP, shield, ultimate points,
// score or money. It accepts thousands separators ("9,900", and "9.900"
// because the rec model often reads the HUD comma as a period), internal
// spaces, and the common digit misreads PP-OCR produces for HUD fonts (O->0,
// I/l/L->1, S->5, B->8, and so on). Anything else, including labels such as
// "DEF 0 - 2 ATK", makes it return false.
func ParseNumber(text string) (int, bool) {
	normalized := NormalizeText(text)
	if normalized == "" {
		return 0, false
	}
	var digits strings.Builder
	for _, r := range normalized {
		switch r {
		case ',', '.', ' ':
			continue
		}
		digit, ok := digitGlyph(r)
		if !ok {
			return 0, false
		}
		digits.WriteByte('0' + digit)
	}
	value := digits.String()
	if value == "" || len(value) > 9 {
		return 0, false
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return number, true
}

// ParseTimer parses a round timer into whole seconds. "0:39" and "1:40" are
// read as M:SS. The sub-minute countdown shown late in a round ("14.64") is
// accepted as a decimal and truncated to seconds. Text with other characters
// makes it return false.
func ParseTimer(text string) (int, bool) {
	normalized := NormalizeText(text)
	if normalized == "" {
		return 0, false
	}
	var digits strings.Builder
	for _, r := range normalized {
		digit, ok := digitGlyph(r)
		if !ok {
			digits.WriteRune(r)
			continue
		}
		digits.WriteByte('0' + digit)
	}
	value := strings.ReplaceAll(digits.String(), " ", "")

	if match := timerClockRE.FindStringSubmatch(value); match != nil {
		minutes, _ := strconv.Atoi(match[1])
		seconds, _ := strconv.Atoi(match[2])
		// A period is accepted as a colon because the HUD font's colon is
		// often read as a dot; the SS field still has to be a valid second.
		if seconds <= 59 {
			return minutes*60 + seconds, true
		}
	}
	if match := timerDecimal.FindStringSubmatch(value); match != nil {
		seconds, _ := strconv.Atoi(match[1])
		if seconds > 59 {
			return 0, false
		}
		return seconds, true
	}
	return 0, false
}

// ParseScore parses the two sides of a top-bar score such as "13 - 7" or a
// label-rich reading such as "DEF 0 - 2 ATK". Both values must be 0..99.
func ParseScore(text string) (left, right int, ok bool) {
	normalized := NormalizeText(text)
	if normalized == "" {
		return 0, 0, false
	}
	var digits strings.Builder
	for _, r := range normalized {
		if digit, ok := digitGlyph(r); ok {
			digits.WriteByte('0' + digit)
			continue
		}
		digits.WriteRune(r)
	}
	match := scoreRE.FindStringSubmatch(digits.String())
	if match == nil {
		return 0, 0, false
	}
	left, _ = strconv.Atoi(match[1])
	right, _ = strconv.Atoi(match[2])
	return left, right, true
}

// digitGlyph maps one rune to a decimal digit. The substitutions mirror the
// confusion table v2t uses for the broadcast HUD fonts.
func digitGlyph(r rune) (byte, bool) {
	switch r {
	case '0', 'O', 'o', 'D', 'Q', '口':
		return 0, true
	case '1', 'I', 'l', 'L', '|', '!':
		return 1, true
	case '2', 'Z', 'z':
		return 2, true
	case '3', 'З':
		return 3, true
	case '4':
		return 4, true
	case '5', 'S', 's':
		return 5, true
	case '6', 'G':
		return 6, true
	case '7':
		return 7, true
	case '8', 'B', 'b':
		return 8, true
	case '9':
		return 9, true
	}
	return 0, false
}
