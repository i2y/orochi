// Package pyunicode contains Unicode 16.0.0 character tables matching
// CPython 3.14.6. Go's unicode package is newer (Unicode 17), so these
// generated tables are used by the tokenizer's PEP 3131 identifier check.
package pyunicode

//go:generate python3 -I gen/gen.py

type unicodeRange struct {
	lo uint32
	hi uint32
}

func inRanges(rs []unicodeRange, r rune) bool {
	if r < 0 || r > 0x10FFFF {
		return false
	}
	x := uint32(r)
	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi) / 2
		if x < rs[mid].lo {
			hi = mid
		} else if x > rs[mid].hi {
			lo = mid + 1
		} else {
			return true
		}
	}
	return false
}

// IsXIDStart reports whether r has CPython 3.14.6's XID_Start property.
// The underscore is not part of XID_Start; identifiers special-case it.
func IsXIDStart(r rune) bool {
	return inRanges(xidStartRanges, r)
}

// IsXIDContinue reports whether r has CPython 3.14.6's XID_Continue property.
func IsXIDContinue(r rune) bool {
	return inRanges(xidContinueRanges, r)
}

// IsPrintable reports whether chr(r).isprintable() is true in CPython 3.14.6.
func IsPrintable(r rune) bool {
	return inRanges(printableRanges, r)
}
