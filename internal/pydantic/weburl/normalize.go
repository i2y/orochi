package weburl

import (
	"slices"
	"unicode/utf8"
)

// This file does the work of idna_adapter 1.2.0 (Uts46Mapper of ICU4X and the Unicode properties) on the tables of tables.go: mapping and NFC in
// one pass over a label.

const (
	mapValid      = 0
	mapIgnored    = 1
	mapDisallowed = 2
	mapFirst      = 3
)

// The bidirectional classes that UTS 46 looks at; 0 is any other class.
type bidiClass uint8

const (
	bidiL bidiClass = iota + 1
	bidiR
	bidiAL
	bidiAN
	bidiEN
	bidiES
	bidiCS
	bidiET
	bidiON
	bidiBN
	bidiNSM
)

type joiningType uint8

const (
	joinNone joiningType = iota // non-joining and join-causing
	joinLeft
	joinRight
	joinDual
	joinTransparent
)

// charProps: combining class << 8 | is a mark << 7 | joining type << 4 | bidirectional class
type charProps uint16

func (p charProps) combining() uint8     { return uint8(p >> 8) }
func (p charProps) isMark() bool         { return p&0x80 != 0 }
func (p charProps) joining() joiningType { return joiningType(p >> 4 & 7) }
func (p charProps) bidi() bidiClass      { return bidiClass(p & 15) }

// findRange returns the index of the range that has c. The first range starts at 0.
func findRange(starts []uint32, c rune) int {
	lo, hi := 0, len(starts)
	for hi-lo > 1 {
		m := int(uint(lo+hi) >> 1)
		if starts[m] <= uint32(c) {
			lo = m
		} else {
			hi = m
		}
	}
	return lo
}

func propsOf(c rune) charProps {
	return charProps(propsValues[findRange(propsStarts[:], c)])
}

const (
	hangulSBase, hangulLBase, hangulVBase, hangulTBase = 0xAC00, 0x1100, 0x1161, 0x11A7
	hangulLCount, hangulVCount, hangulTCount           = 19, 21, 28
	hangulSCount                                       = hangulLCount * hangulVCount * hangulTCount
)

// appendMapped appends what UTS 46 maps c to, canonically decomposed. An ignored character is left out, or is an error when validate is set.
// U+FFFD, which is disallowed itself, stands for a disallowed character.
func appendMapped(dst []rune, c rune, validate bool) []rune {
	if c < utf8.RuneSelf {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		return append(dst, c)
	}
	if s := c - hangulSBase; 0 <= s && s < hangulSCount {
		dst = append(dst, hangulLBase+s/(hangulVCount*hangulTCount), hangulVBase+s%(hangulVCount*hangulTCount)/hangulTCount)
		if t := s % hangulTCount; t != 0 {
			dst = append(dst, hangulTBase+t)
		}
		return dst
	}
	switch v := mappingValues[findRange(mappingStarts[:], c)]; v {
	case mapValid:
		return append(dst, c)
	case mapIgnored:
		if validate {
			dst = append(dst, utf8.RuneError)
		}
		return dst
	case mapDisallowed:
		return append(dst, utf8.RuneError)
	default:
		at := int(v - mapFirst)
		for _, m := range mappingTexts[at+1 : at+1+int(mappingTexts[at])] {
			dst = append(dst, m)
		}
		return dst
	}
}

// mapNormalize maps the characters of label and normalizes the result to NFC.
func mapNormalize(label string) []rune {
	out := make([]rune, 0, len(label))
	for len(label) > 0 {
		c, size := decodeRune(label)
		out = appendMapped(out, c, false)
		label = label[size:]
	}
	return composeNFC(out)
}

// normalizeValidate does the same for a label that came out of Punycode: there the ignored characters are errors, and the caller compares the
// result with the label, so that a character that is mapped or not in NFC is found.
func normalizeValidate(label []rune) []rune {
	out := make([]rune, 0, len(label))
	for _, c := range label {
		out = appendMapped(out, c, true)
	}
	return composeNFC(out)
}

// composeNFC orders the marks of a decomposed text and composes it in place.
func composeNFC(s []rune) []rune {
	// Below U+0300 nothing reorders or composes.
	first := slices.IndexFunc(s, func(c rune) bool { return c >= 0x300 })
	if first < 0 {
		return s
	}
	type mark struct {
		c     rune
		class uint8
	}
	var marks []mark
	starter := first - 1 // the place of the last starter in the output, or -1
	n := first
	compose := func(c rune, class uint8, last int) bool { // last: the class of the character before, or -1 if that is the starter
		if starter < 0 || last >= int(class) && last >= 0 {
			return false
		}
		composite, ok := composePair(s[starter], c)
		if ok {
			s[starter] = composite
		}
		return ok
	}
	for i := first; i < len(s); {
		marks = marks[:0]
		j := i
		for ; j < len(s); j++ {
			class := uint8(0)
			if s[j] >= 0x300 {
				class = propsOf(s[j]).combining()
			}
			if class == 0 {
				break
			}
			marks = append(marks, mark{s[j], class})
		}
		if len(marks) > 1 {
			slices.SortStableFunc(marks, func(a, b mark) int { return int(a.class) - int(b.class) })
		}
		last := -1
		for _, m := range marks {
			if !compose(m.c, m.class, last) {
				s[n] = m.c
				n++
				last = int(m.class)
			}
		}
		if j < len(s) {
			c := s[j]
			j++
			if !compose(c, 0, last) {
				starter = n
				s[n] = c
				n++
			}
		}
		i = j
	}
	return s[:n]
}

func composePair(a, b rune) (rune, bool) {
	if l := a - hangulLBase; 0 <= l && l < hangulLCount {
		if v := b - hangulVBase; 0 <= v && v < hangulVCount {
			return hangulSBase + (l*hangulVCount+v)*hangulTCount, true
		}
	}
	if s := a - hangulSBase; 0 <= s && s < hangulSCount && s%hangulTCount == 0 {
		if t := b - hangulTBase; 0 < t && t < hangulTCount {
			return a + t, true
		}
	}
	key := uint64(a)<<42 | uint64(b)<<21
	i, _ := slices.BinarySearch(compositions[:], key)
	if i < len(compositions) && compositions[i]>>21 == key>>21 {
		return rune(compositions[i] & (1<<21 - 1)), true
	}
	return 0, false
}
