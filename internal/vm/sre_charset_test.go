package vm

import "testing"

// TestSreSetBitmaps compares the bitmaps of prepared sets with the walk of the
// operations of the set, for every character below 256.
func TestSreSetBitmaps(t *testing.T) {
	charset := []SRE_CODE{SRE_OP_CHARSET, 0x00002400, 0x03ff0000, 0x87fffffe, 0x07fffffe, 1, 0, 0x80000000, 0xff7fffff}
	big := make([]SRE_CODE, 0, 100)
	big = append(big, SRE_OP_BIGCHARSET, 2)
	for i := 0; i < 256/SIZEOF_SRE_CODE; i++ {
		big = append(big, 0x00010001)
	}
	for i := 0; i < 16; i++ {
		big = append(big, 0x9e3779b9*SRE_CODE(i+1))
	}
	sets := [][]SRE_CODE{
		{SRE_OP_NEGATE},
		{SRE_OP_LITERAL, 'a'},
		{SRE_OP_LITERAL, 0x100},
		{SRE_OP_NEGATE, SRE_OP_LITERAL, 'a', SRE_OP_LITERAL, 0xff},
		{SRE_OP_RANGE, 'a', 'z', SRE_OP_RANGE, 0xf0, 0x3000},
		{SRE_OP_RANGE, 'z', 'a'},
		{SRE_OP_NEGATE, SRE_OP_RANGE, 0, 0xffffffff},
		{SRE_OP_RANGE_UNI_IGNORE, 'A', 'Z'},
		{SRE_OP_RANGE_UNI_IGNORE, 0x178, 0x3a9},
		{SRE_OP_LITERAL, 'a', SRE_OP_NEGATE, SRE_OP_LITERAL, 'b', SRE_OP_LITERAL, 'a'},
		charset,
		append([]SRE_CODE{SRE_OP_NEGATE}, charset...),
		big,
		append(append([]SRE_CODE{SRE_OP_NEGATE, SRE_OP_CATEGORY, SRE_CATEGORY_UNI_DIGIT}, big...), SRE_OP_LITERAL, 'x'),
	}
	for category := range sre_latin1_categories {
		if category == SRE_CATEGORY_LOC_WORD || category == SRE_CATEGORY_LOC_NOT_WORD {
			continue
		}
		c := SRE_CODE(category)
		sets = append(sets, []SRE_CODE{SRE_OP_CATEGORY, c}, []SRE_CODE{SRE_OP_NEGATE, SRE_OP_CATEGORY, c, SRE_OP_LITERAL, '-'})
	}
	state := new(SRE_STATE)
	for _, code := range sets {
		code = append(code, SRE_OP_FAILURE)
		var set sre_set
		if !set.init(code) {
			t.Errorf("%v: no bitmap", code)
			continue
		}
		if len(set.code) != len(code) {
			t.Errorf("%v: the set has %d words", code, len(set.code))
		}
		for ch := range 256 {
			if got, want := set.latin1.has(uint8(ch)), sre_ucs_charset(state, code, SRE_CODE(ch)); got != want {
				t.Errorf("%v: %#x: %v, want %v", code, ch, got, want)
			}
		}
	}
	var set sre_set
	if set.init([]SRE_CODE{SRE_OP_CATEGORY, SRE_CATEGORY_LOC_WORD, SRE_OP_FAILURE}) {
		t.Error("a set of the locale has a bitmap")
	}
	if set.init([]SRE_CODE{SRE_OP_FAILURE}) {
		t.Error("a set of one word has a bitmap")
	}
}
