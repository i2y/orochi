package weburl

import (
	"math"
	"math/bits"
	"slices"
	"unicode/utf8"
)

// This file is a translation of idna 1.1.0, src/punycode.rs (rust-url, MIT OR Apache-2.0).

// The Bootstring parameters for Punycode.
const (
	punyBase        = 36
	punyTMin        = 1
	punyTMax        = 26
	punySkew        = 38
	punyDamp        = 700
	punyInitialBias = 72
	punyInitialN    = 0x80
)

func punyAdapt(delta, numPoints uint32, firstTime bool) uint32 {
	if firstTime {
		delta /= punyDamp
	} else {
		delta /= 2
	}
	delta += delta / numPoints
	k := uint32(0)
	for delta > ((punyBase-punyTMin)*punyTMax)/2 {
		delta /= punyBase - punyTMin
		k += punyBase
	}
	return k + ((punyBase-punyTMin+1)*delta)/(delta+punySkew)
}

func punyDigit(c byte) (uint32, bool) {
	switch {
	case '0' <= c && c <= '9':
		return uint32(c-'0') + 26, true
	case 'A' <= c && c <= 'Z':
		return uint32(c - 'A'), true
	case 'a' <= c && c <= 'z':
		return uint32(c - 'a'), true
	}
	return 0, false
}

type insertion struct {
	pos int
	c   rune
}

// punycodeDecode decodes a label without its prefix. lower: the ASCII letters of the label are made lower case (the internal caller of the
// original, whose char input is lower case already, and whose byte input is not).
func punycodeDecode(input string, lower bool) ([]rune, bool) {
	// The basic (ASCII) code points stand as they are before the last delimiter, if any.
	base := ""
	for i := len(input) - 1; i >= 0; i-- {
		if input[i] == '-' {
			base = input[:i]
			if i > 0 {
				input = input[i+1:]
			}
			break
		}
	}
	for i := 0; i < len(base); i++ {
		if base[i] >= utf8.RuneSelf {
			return nil, false
		}
	}

	var insertions []insertion
	length := uint32(len(base))
	codePoint, bias, i := uint32(punyInitialN), uint32(punyInitialBias), uint32(0)
	for p := 0; p < len(input); {
		previousI := i
		weight, k := uint32(1), uint32(punyBase)
		// A generalized variable-length integer: the delta that is added to i.
		for {
			if p == len(input) {
				return nil, false // the end of the input before the end of the delta
			}
			digit, ok := punyDigit(input[p])
			p++
			if !ok {
				return nil, false
			}
			hi, product := bits.Mul32(digit, weight)
			if hi != 0 || product > math.MaxUint32-i {
				return nil, false
			}
			i += product
			t := k - bias
			if k <= bias {
				t = punyTMin
			} else if k >= bias+punyTMax {
				t = punyTMax
			}
			if digit < t {
				break
			}
			hi, weight = bits.Mul32(weight, punyBase-t)
			if hi != 0 {
				return nil, false
			}
			k += punyBase
		}
		bias = punyAdapt(i-previousI, length+1, previousI == 0)

		// i was supposed to wrap around from length+1 to 0, incrementing codePoint each time.
		n := i / (length + 1)
		if n > math.MaxUint32-codePoint {
			return nil, false
		}
		codePoint += n
		i %= length + 1
		if codePoint > utf8.MaxRune || 0xD800 <= codePoint && codePoint <= 0xDFFF {
			return nil, false
		}
		// Move earlier insertions farther out in the string.
		for j := range insertions {
			if insertions[j].pos >= int(i) {
				insertions[j].pos++
			}
		}
		insertions = append(insertions, insertion{int(i), rune(codePoint)})
		length++
		i++
	}

	slices.SortStableFunc(insertions, func(a, b insertion) int { return a.pos - b.pos })
	out := make([]rune, 0, len(base)+len(insertions))
	for _, ins := range insertions {
		for len(out) < ins.pos && base != "" {
			out = append(out, punyBasic(base[0], lower))
			base = base[1:]
		}
		out = append(out, ins.c)
	}
	for i := 0; i < len(base); i++ {
		out = append(out, punyBasic(base[i], lower))
	}
	return out, true
}

func punyBasic(b byte, lower bool) rune {
	if lower && 'A' <= b && b <= 'Z' {
		b += 'a' - 'A'
	}
	return rune(b)
}

// DecodePunycode decodes a label without its "xn--".
func DecodePunycode(label string) (string, bool) {
	r, ok := punycodeDecode(label, false)
	return string(r), ok
}

// appendPunycode appends the Punycode form of label. It fails when a number overflows, which needs far more than the 63 characters of a label.
func appendPunycode(dst []byte, label []rune) ([]byte, bool) {
	basic := uint32(0)
	for _, c := range label {
		if c < utf8.RuneSelf {
			dst = append(dst, byte(c))
			basic++
		}
	}
	if basic > 0 {
		dst = append(dst, '-')
	}
	codePoint, delta, bias, processed := uint32(punyInitialN), uint32(0), uint32(punyInitialBias), basic
	for processed < uint32(len(label)) {
		// All code points below codePoint are done. Find the next larger one.
		next := uint32(math.MaxUint32)
		for _, c := range label {
			if uint32(c) >= codePoint && uint32(c) < next {
				next = uint32(c)
			}
		}
		hi, product := bits.Mul32(next-codePoint, processed+1)
		if hi != 0 || product > math.MaxUint32-delta {
			return dst, false
		}
		delta += product
		codePoint = next
		for _, r := range label {
			c := uint32(r)
			if c < codePoint {
				if delta == math.MaxUint32 {
					return dst, false
				}
				delta++
			}
			if c == codePoint {
				// delta as a generalized variable-length integer
				q := delta
				for k := uint32(punyBase); ; k += punyBase {
					t := k - bias
					if k <= bias {
						t = punyTMin
					} else if k >= bias+punyTMax {
						t = punyTMax
					}
					if q < t {
						break
					}
					dst = append(dst, punyDigitChar(t+(q-t)%(punyBase-t)))
					q = (q - t) / (punyBase - t)
				}
				dst = append(dst, punyDigitChar(q))
				bias = punyAdapt(delta, processed+1, processed == basic)
				delta = 0
				processed++
			}
		}
		delta++
		codePoint++
	}
	return dst, true
}

func punyDigitChar(v uint32) byte {
	if v < 26 {
		return byte(v) + 'a'
	}
	return byte(v-26) + '0'
}
