package history

import (
	"math"
	"regexp"
	"strings"
)

// The token estimate of Claude Code 2.1.353 (changelog: auto-compact
// "no longer starts too late with code or non-English text"). Up to
// 2.1.352 it was one token per 3 characters for any text. The rule below
// is 2.1.353's: its weight table was read from the binary and the way
// the weights combine was measured with live probes, to the token
// (docs/cc-parity/captures/cc-2.1.353/auto-compact-estimate-rule).
//
// The text is read as UTF-16 code units (a character outside the BMP is
// two units). Each unit has a class, by code point range. A run is a
// stretch of units of one class. A run costs
//
//	start + perUnit*min(n, 16) + long*(n-16 when n > 16)
//
// and, in the two "other" classes, a unit past the 16th that repeats the
// unit before it costs repeat instead of long (a ruled line of "=" is
// cheap). Classes with no long weight cost perUnit for every unit. The
// sum over all runs is rounded to the nearest whole number (halves up).

// estimateRunHead is the number of units of a run counted at the per-unit
// weight before the long-run weight applies.
const estimateRunHead = 16

// estimateWeight is the cost of one class. hasLong is false for the
// classes with only {perUnit, start}; hasRepeat is true for the two
// "other" classes.
type estimateWeight struct {
	perUnit, start, long, repeat float64
	hasLong, hasRepeat           bool
}

// estimateClass indexes a weight table.
type estimateClass int

const (
	estOtherWide  estimateClass = iota // U+0080..U+FFFF not named below (and surrogates)
	estOtherASCII                      // U+0000..U+007F not named below: punctuation, symbols, controls
	estLower                           // a-z
	estUpper                           // A-Z
	estDigit                           // 0-9
	estBlank                           // space, tab
	estLineEnd                         // \n, \r
	estLatinExt                        // U+00C0..U+036F, U+1E00..U+1EFF
	estGreek                           // U+0370..U+03FF
	estCyrillic                        // U+0400..U+052F
	estHebrewArab                      // U+0530..U+08FF
	estIndic                           // U+0900..U+1DFF
	estKana                            // U+3040..U+30FF
	estHan                             // U+3400..U+9FFF
	estHangul                          // U+AC00..U+D7AF
	estClasses
)

type estimateTable [estClasses]estimateWeight

func w2(perUnit, start float64) estimateWeight {
	return estimateWeight{perUnit: perUnit, start: start}
}

func w3(perUnit, start, long float64) estimateWeight {
	return estimateWeight{perUnit: perUnit, start: start, long: long, hasLong: true}
}

func w4(perUnit, start, long, repeat float64) estimateWeight {
	return estimateWeight{perUnit: perUnit, start: start, long: long, repeat: repeat, hasLong: true, hasRepeat: true}
}

// estimateNew holds the weights for Opus 4.7 and later models, and for
// any model Claude Code does not know (it is the default).
var estimateNew = estimateTable{
	estOtherWide:  w4(0.92, 0, 0.92, 0.6),
	estOtherASCII: w4(0.4, 0.88, 0.95, 0.1),
	estLower:      w3(0.2, 0.46, 0.71),
	estUpper:      w3(0.74, 0.64, 0.92),
	estDigit:      w3(0.15, 1.47, 0.33),
	estBlank:      w2(0.05, 0),
	estLineEnd:    w2(0, 1.25),
	estLatinExt:   w2(1.6, 0),
	estGreek:      w2(0.74, 0),
	estCyrillic:   w2(0.42, 0),
	estHebrewArab: w2(0.72, 0),
	estIndic:      w2(0.9, 0),
	estKana:       w2(0.77, 0),
	estHan:        w2(1.07, 0),
	estHangul:     w2(1.31, 0),
}

// estimateOld holds the weights for the Claude models before Opus 4.7:
// the table's second set, which differs in three classes.
var estimateOld = func() estimateTable {
	t := estimateNew
	t[estOtherASCII] = w4(0.36, 0.74, 0.78, 0.1)
	t[estLower] = w3(0.06, 0.68, 0.6)
	t[estUpper] = w3(0.35, 0.28, 0.65)
	return t
}()

// estimateClassOf returns the class of one UTF-16 code unit.
func estimateClassOf(u uint16) estimateClass {
	switch {
	case u >= 'a' && u <= 'z':
		return estLower
	case u >= 'A' && u <= 'Z':
		return estUpper
	case u >= '0' && u <= '9':
		return estDigit
	case u == ' ' || u == '\t':
		return estBlank
	case u == '\n' || u == '\r':
		return estLineEnd
	case u < 0x80:
		return estOtherASCII
	case u >= 0xC0 && u <= 0x36F, u >= 0x1E00 && u <= 0x1EFF:
		return estLatinExt
	case u >= 0x370 && u <= 0x3FF:
		return estGreek
	case u >= 0x400 && u <= 0x52F:
		return estCyrillic
	case u >= 0x530 && u <= 0x8FF:
		return estHebrewArab
	case u >= 0x900 && u <= 0x1DFF:
		return estIndic
	case u >= 0x3040 && u <= 0x30FF:
		return estKana
	case u >= 0x3400 && u <= 0x9FFF:
		return estHan
	case u >= 0xAC00 && u <= 0xD7AF:
		return estHangul
	}
	return estOtherWide
}

// estimateWith estimates s with one weight table.
func estimateWith(t *estimateTable, s string) int64 {
	if s == "" {
		return 0
	}
	var (
		total  float64
		class  estimateClass
		n      int // units in the current run
		repeat int // units past the head that repeat the unit before them
		prev   uint16
	)
	flush := func() {
		if n == 0 {
			return
		}
		w := &t[class]
		// The explicit conversions keep each product a rounded float64
		// (no fused multiply-add), and the order of the additions is the
		// one that reproduces Claude Code's rounding of exact halves.
		if !w.hasLong {
			total += float64(w.perUnit*float64(n)) + w.start
			return
		}
		head, tail := n, 0
		if n > estimateRunHead {
			head, tail = estimateRunHead, n-estimateRunHead
		}
		cost := w.start + float64(w.perUnit*float64(head)) + float64(w.long*float64(tail-repeat))
		if repeat > 0 {
			cost += float64(w.repeat * float64(repeat))
		}
		total += cost
	}
	unit := func(u uint16) {
		c := estimateClassOf(u)
		if n == 0 || c != class {
			flush()
			class, n, repeat = c, 0, 0
		}
		if n >= estimateRunHead && u == prev && t[c].hasRepeat {
			repeat++
		}
		n++
		prev = u
	}
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			unit(uint16(0xD800 + (r>>10)&0x3FF))
			unit(uint16(0xDC00 + r&0x3FF))
			continue
		}
		unit(uint16(r))
	}
	flush()
	return int64(math.Floor(total + 0.5))
}

// olderTokenizerNames are the model names measured to get the second
// set of weights in Claude Code 2.1.353 (hello-word probes, 2026-12-21),
// as parts of the name: a Bedrock id or a proxy's name around one of
// them counts too.
var olderTokenizerNames = []string{
	"claude-opus-4-5",
	"claude-opus-4-6",
	"claude-sonnet-4-5",
	"claude-sonnet-4-6",
	"claude-haiku-4-5",
	"claude-sonnet-4-0",
	"claude-3-7-sonnet",
}

// claudeSonnet4Dated matches Sonnet 4's dated id (claude-sonnet-4-20250514).
var claudeSonnet4Dated = regexp.MustCompile(`claude-sonnet-4-\d{8}`)

// olderTokenizer reports whether model gets the second set of weights.
// Every other name gets the default ones, as measured: Opus 4.7 and
// later, aliases, models of other vendors, and also Opus 4, Opus 4.1
// and "claude-sonnet-3-7", which Claude Code 2.1.353 does not treat as
// the older kind.
func olderTokenizer(model string) bool {
	m := strings.ToLower(model)
	for _, name := range olderTokenizerNames {
		if strings.Contains(m, name) {
			return true
		}
	}
	return claudeSonnet4Dated.MatchString(m)
}
