// Sets of a pattern, prepared for the matching engine. C's engine walks the
// operations of a set for each character; here the characters below 256, which
// are nearly all that a program meets, are looked up in a bitmap that is made
// when the pattern is compiled.

package vm

import "slices"

// SRE_OP_SET stands for the operations of a set in the code that the engine
// runs: <SET> <index>, where index is that of the set in the pattern's sets.
// It is an operation of orochi's own, which _sre.compile() makes and never
// accepts.
const SRE_OP_SET = ^SRE_CODE(0)

// sre_set is a set of a pattern.
type sre_set struct {
	// latin1 has the bit ch for each character ch below 256 in the set.
	latin1 sre_bitmap
	// code is the set as it was compiled, for the other characters.
	code []SRE_CODE
}

// sre_bitmap is a set of characters below 256.
type sre_bitmap [8]uint32

func (b *sre_bitmap) has(ch uint8) bool { return b[ch>>5]>>(ch&31)&1 != 0 }

// sre_in reports whether ch is in the set at code[s:].
func sre_in(state *SRE_STATE, code []SRE_CODE, s int, ch SRE_CODE) bool {
	if ch < 256 && code[s] == SRE_OP_SET {
		return state.sets[code[s+1]].latin1.has(uint8(ch))
	}
	return sre_in_code(state, code[s:], ch)
}

// sre_in_code is sre_in for a character that no bitmap has.
//
//go:noinline
func sre_in_code(state *SRE_STATE, set []SRE_CODE, ch SRE_CODE) bool {
	if set[0] == SRE_OP_SET {
		set = state.sets[set[1]].code
	}
	return sre_ucs_charset(state, set, ch)
}

// sre_prepare makes the code that the engine runs: that of the pattern, with
// SRE_OP_SET for the sets, which are at the indices starts of the code. A set
// that depends on the locale stays as it is.
func sre_prepare(self *PatternObject, starts []int) {
	self.run = self.code
	for _, s := range starts {
		var set sre_set
		if !set.init(self.code[s:]) {
			continue
		}
		if len(self.sets) == 0 {
			self.run = slices.Clone(self.code)
		}
		// The charset of INFO is often that of the first operation.
		i := slices.IndexFunc(self.sets[:min(len(self.sets), 8)], func(old sre_set) bool {
			return slices.Equal(old.code, set.code)
		})
		if i < 0 {
			i = len(self.sets)
			self.sets = append(self.sets, set)
		}
		self.run[s], self.run[s+1] = SRE_OP_SET, SRE_CODE(i)
	}
}

// init makes the bitmap of the set that code starts with, as sre_ucs_charset
// reads it. It returns false for a set that depends on the locale, and for one
// without room for the two words of SRE_OP_SET.
func (set *sre_set) init(code []SRE_CODE) bool {
	// rest are the characters that no operation has decided yet.
	var rest sre_bitmap
	for i := range rest {
		rest[i] = ^uint32(0)
	}
	ok := true
	decide := func(m *sre_bitmap) {
		for i := range rest {
			if ok {
				set.latin1[i] |= rest[i] & m[i]
			}
			rest[i] &^= m[i]
		}
	}
	for s := 0; ; {
		var m sre_bitmap
		op := code[s]
		s++
		switch op {
		case SRE_OP_FAILURE:
			ok = !ok
			decide(&rest)
			set.code = code[:s]
			return s >= 2
		case SRE_OP_NEGATE:
			ok = !ok
			continue
		case SRE_OP_LITERAL:
			m.add(code[s], code[s])
			s++
		case SRE_OP_RANGE:
			m.add(code[s], code[s+1])
			s += 2
		case SRE_OP_RANGE_UNI_IGNORE:
			m.add(code[s], code[s+1])
			for ch := SRE_CODE(0); ch < 256; ch++ {
				if up := sre_upper_unicode(ch); code[s] <= up && up <= code[s+1] {
					m.add(ch, ch)
				}
			}
			s += 2
		case SRE_OP_CATEGORY:
			category := code[s]
			if category == SRE_CATEGORY_LOC_WORD || category == SRE_CATEGORY_LOC_NOT_WORD {
				return false
			}
			m = sre_latin1_categories[category]
			s++
		case SRE_OP_CHARSET:
			copy(m[:], code[s:])
			s += 256 / SRE_CODE_BITS
		case SRE_OP_BIGCHARSET:
			count := int(code[s])
			s++
			block := int(sre_code_byte(code[s:], 0))
			s += 256 / SIZEOF_SRE_CODE
			copy(m[:], code[s+block*(256/SRE_CODE_BITS):])
			s += count * (256 / SRE_CODE_BITS)
		default:
			return false
		}
		decide(&m)
	}
}

// add adds the characters lo to hi.
func (b *sre_bitmap) add(lo, hi SRE_CODE) {
	for ch := lo; ch <= hi && ch < 256; ch++ {
		b[ch>>5] |= 1 << (ch & 31)
	}
}

// sre_latin1_categories are the characters below 256 of each category that
// does not depend on the locale.
var sre_latin1_categories = [...]sre_bitmap{
	SRE_CATEGORY_DIGIT:             {0x00000000, 0x03ff0000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_NOT_DIGIT:         {0xffffffff, 0xfc00ffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_SPACE:             {0x00003e00, 0x00000001, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_NOT_SPACE:         {0xffffc1ff, 0xfffffffe, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_WORD:              {0x00000000, 0x03ff0000, 0x87fffffe, 0x07fffffe, 0x00000000, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_NOT_WORD:          {0xffffffff, 0xfc00ffff, 0x78000001, 0xf8000001, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_LINEBREAK:         {0x00000400, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_NOT_LINEBREAK:     {0xfffffbff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_UNI_DIGIT:         {0x00000000, 0x03ff0000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_UNI_NOT_DIGIT:     {0xffffffff, 0xfc00ffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_UNI_SPACE:         {0xf0003e00, 0x00000001, 0x00000000, 0x00000000, 0x00000020, 0x00000001, 0x00000000, 0x00000000},
	SRE_CATEGORY_UNI_NOT_SPACE:     {0x0fffc1ff, 0xfffffffe, 0xffffffff, 0xffffffff, 0xffffffdf, 0xfffffffe, 0xffffffff, 0xffffffff},
	SRE_CATEGORY_UNI_WORD:          {0x00000000, 0x03ff0000, 0x87fffffe, 0x07fffffe, 0x00000000, 0x762c0400, 0xff7fffff, 0xff7fffff},
	SRE_CATEGORY_UNI_NOT_WORD:      {0xffffffff, 0xfc00ffff, 0x78000001, 0xf8000001, 0xffffffff, 0x89d3fbff, 0x00800000, 0x00800000},
	SRE_CATEGORY_UNI_LINEBREAK:     {0x70003c00, 0x00000000, 0x00000000, 0x00000000, 0x00000020, 0x00000000, 0x00000000, 0x00000000},
	SRE_CATEGORY_UNI_NOT_LINEBREAK: {0x8fffc3ff, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffdf, 0xffffffff, 0xffffffff, 0xffffffff},
}
