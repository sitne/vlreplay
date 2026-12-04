package hudocr

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Charset is the CTC alphabet of a PP-OCR recognition model. Index 0 is the
// blank class, the model's character list follows, and PP-OCR's trailing space
// class is appended.
//
// The list is taken from the model's "character" metadata, the same source
// RapidOCR reads. That keeps the class indices aligned with the pinned model
// instead of shipping a separate keys file that could drift.
//
// HUD OCR only ever needs digits, a few separators and uppercase Latin (words
// such as DEF, ATK and ROUND), so classes outside that alphabet are treated as
// blank during decoding. The pinned model's dictionary is Chinese, and a
// recogniser can otherwise turn a digit into a plausible CJK character with
// high confidence; dropping those classes keeps the input to the field parsers
// honest.
type Charset struct {
	chars   []string
	allowed []bool
}

// LoadCharset reads the "character" metadata embedded in the ONNX model at
// modelPath and builds a Charset from it. It returns ErrCharsetMissing when the
// model has no such metadata.
func LoadCharset(modelPath string) (*Charset, error) {
	meta, err := readModelMetadata(modelPath)
	if err != nil {
		return nil, err
	}
	text, ok := meta[metadataKeyCharacter]
	if !ok || strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: %s metadata is absent", ErrCharsetMissing, metadataKeyCharacter)
	}
	// PaddleOCR stores one character per line, including punctuation and
	// digits. Only line endings are stripped; a space is a real class and is
	// appended by NewCharset, not stored in the file.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return NewCharset(lines)
}

// NewCharset builds a Charset from the model's character list (without the CTC
// blank and without the trailing space class). PP-OCR rec dictionaries are
// plain newline-separated character lists, so callers normally use
// LoadCharset instead of calling this directly.
func NewCharset(characters []string) (*Charset, error) {
	if len(characters) < 2 {
		return nil, fmt.Errorf("%w: %d entries", ErrCharsetInvalid, len(characters))
	}
	chars := make([]string, 0, len(characters)+2)
	chars = append(chars, "") // CTC blank
	for i, character := range characters {
		if character == "" {
			return nil, fmt.Errorf("%w: entry %d is empty", ErrCharsetInvalid, i)
		}
		chars = append(chars, character)
	}
	chars = append(chars, " ") // PP-OCR appends a space class after the list

	allowed := make([]bool, len(chars))
	for i, character := range chars {
		allowed[i] = i != 0 && isHUDRuneClass(character)
	}
	return &Charset{chars: chars, allowed: allowed}, nil
}

// isHUDRuneClass reports whether a model class is a single rune the HUD field
// parsers can use. Lowercase Latin is allowed because NormalizeText folds it to
// uppercase; a multi-rune class is treated as unusable.
func isHUDRuneClass(character string) bool {
	if utf8.RuneCountInString(character) != 1 {
		return false
	}
	r, _ := utf8.DecodeRuneInString(character)
	return isHUDRune(r)
}

func isHUDRune(r rune) bool {
	switch {
	case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		return true
	case r == ':' || r == ',' || r == '.' || r == '/' || r == '-' || r == ' ':
		return true
	}
	return false
}

// Len reports the number of CTC classes, including the blank and the space.
func (c *Charset) Len() int {
	if c == nil {
		return 0
	}
	return len(c.chars)
}

// Decode chooses the most likely class at each timestep and collapses repeats
// and blanks (greedy CTC). It returns the decoded text and the mean probability
// of the emitted characters. An output with no characters returns "", 0.
func (c *Charset) Decode(scores []float32, steps, classes int) (string, float64, error) {
	if c == nil || len(c.chars) == 0 {
		return "", 0, ErrCharsetInvalid
	}
	if steps <= 0 || classes <= 0 {
		return "", 0, fmt.Errorf("%w: %d steps, %d classes", ErrOutputShape, steps, classes)
	}
	if classes != len(c.chars) {
		return "", 0, fmt.Errorf("%w: model has %d classes but the character list has %d", ErrCharsetInvalid, classes, len(c.chars))
	}
	// Divide instead of multiplying so absurd step/class counts cannot
	// overflow the int check.
	if len(scores) == 0 || len(scores)%steps != 0 || len(scores)/steps != classes {
		return "", 0, fmt.Errorf("%w: %d scores for %d x %d", ErrOutputShape, len(scores), steps, classes)
	}

	var text strings.Builder
	var confidence float64
	emitted := 0
	previous := -1
	for step := 0; step < steps; step++ {
		base := step * classes
		best := 0
		bestScore := scores[base]
		for class := 1; class < classes; class++ {
			if score := scores[base+class]; score > bestScore {
				best = class
				bestScore = score
			}
		}
		if !c.allowed[best] {
			// Classes outside the HUD alphabet are blank: no character is
			// emitted and their probability does not count towards confidence.
			best = 0
		}
		if best != 0 && best != previous {
			text.WriteString(c.chars[best])
			confidence += float64(bestScore)
			emitted++
		}
		previous = best
	}
	if emitted == 0 {
		return "", 0, nil
	}
	return text.String(), confidence / float64(emitted), nil
}
