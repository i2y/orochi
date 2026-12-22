// Modules/unicodedata.c of CPython 3.15.3.

package pyunicode

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

/* character properties */

type _PyUnicode_DatabaseRecord struct {
	Category                uint8 // index into _PyUnicode_CategoryNames
	Combining               uint8 // combining class value 0 - 255
	Bidirectional           uint8 // index into _PyUnicode_BidirectionalNames
	Mirrored                uint8 // true if mirrored in bidir mode
	EastAsianWidth          uint8 // index into _PyUnicode_EastAsianWidth
	NormalizationQuickCheck uint8 // see is_normalized()
	GraphemeClusterBreak    uint8 // index into _PyUnicode_GraphemeBreakNames
	Incb                    uint8 // index into _PyUnicode_IndicConjunctBreakNames
	ExtPict                 uint8 // true if Extended_Pictographic
}

type changeRecord struct {
	/* sequence of fields should be the same as in merge_old_version */
	BidirChanged          uint8
	CategoryChanged       uint8
	DecimalChanged        uint8
	MirroredChanged       uint8
	EastAsianWidthChanged uint8
	NumericChanged        float64
}

type reindex struct {
	Start int
	Count int
	Index int
}

type namedSequence struct {
	SeqLen int
	Seq    [4]uint16
}

type derivedNameRange struct {
	First    rune
	Last     rune
	PrefixID int
}

type _PyUnicode_Block struct {
	Start rune
	End   rune
	Name  int
}

// UCD selects a Unicode database version, as the self parameter of
// unicodedata.UCD methods does in CPython. A nil *UCD is the current database.
type UCD struct {
	Name          string
	getrecord     func(rune) *changeRecord
	normalization func(rune) rune
}

// UCD_3_2_0 is Unicode database version 3.2.0, used by IDNA.
var UCD_3_2_0 = &UCD{
	Name:          "3.2.0",
	getrecord:     get_change_3_2_0,
	normalization: normalization_3_2_0,
}

func UCD_Check(self *UCD) bool { return self != nil }

func get_old_record(self *UCD, v rune) *changeRecord { return self.getrecord(v) }

func _getrecord_ex(code rune) int {
	index := 0
	if code >= 0 && code < 0x110000 {
		index = packedU16(unicodedata_index1, 2*(int(code)>>unicodedata_SHIFT))
		index = packedU16(unicodedata_index2, 2*((index<<unicodedata_SHIFT)+int(code&((1<<unicodedata_SHIFT)-1))))
	}
	return index
}

func get_change_3_2_0(n rune) *changeRecord {
	index := 0
	if n >= 0 && n < 0x110000 {
		index = packedU8(changes_3_2_0_index, int(n)>>8)
		index = packedU8(changes_3_2_0_data, (index<<8)+int(n&255))
	}
	return &change_records_3_2_0[index]
}

func unicodedata_UCD_decimal_impl(self *UCD, chr rune) (int, bool) {
	haveOld := false
	rc := -1
	c := chr

	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			/* unassigned */
			haveOld = true
			rc = -1
		} else if old.DecimalChanged != 0xFF {
			haveOld = true
			rc = int(old.DecimalChanged)
		}
	}

	if !haveOld {
		rc = _PyUnicode_ToDecimalDigit(c)
	}
	if rc < 0 {
		return 0, false
	}
	return rc, true
}

func unicodedata_UCD_digit_impl(self *UCD, chr rune) (int, bool) {
	_ = self
	rc := _PyUnicode_ToDigit(chr)
	if rc < 0 {
		return 0, false
	}
	return rc, true
}

func unicodedata_UCD_numeric_impl(self *UCD, chr rune) (float64, bool) {
	haveOld := false
	rc := -1.0
	c := chr

	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			/* unassigned */
			haveOld = true
			rc = -1.0
		} else if old.NumericChanged != 0.0 {
			haveOld = true
			rc = old.NumericChanged
		}
	}

	if !haveOld {
		rc = _PyUnicode_ToNumeric(c)
	}
	if rc == -1.0 {
		return 0, false
	}
	return rc, true
}

func unicodedata_UCD_category_impl(self *UCD, chr rune) string {
	c := chr
	index := int(_PyUnicode_Database_Records[_getrecord_ex(c)].Category)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged != 0xFF {
			index = int(old.CategoryChanged)
		}
	}
	return _PyUnicode_CategoryNames[index]
}

func unicodedata_UCD_bidirectional_impl(self *UCD, chr rune) string {
	c := chr
	index := int(_PyUnicode_Database_Records[_getrecord_ex(c)].Bidirectional)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.BidirChanged != 0xFF {
			index = int(old.BidirChanged)
		}
	}
	return _PyUnicode_BidirectionalNames[index]
}

func unicodedata_UCD_combining_impl(self *UCD, chr rune) int {
	c := chr
	index := int(_PyUnicode_Database_Records[_getrecord_ex(c)].Combining)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		}
	}
	return index
}

func unicodedata_UCD_mirrored_impl(self *UCD, chr rune) int {
	c := chr
	index := int(_PyUnicode_Database_Records[_getrecord_ex(c)].Mirrored)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.MirroredChanged != 0xFF {
			index = int(old.MirroredChanged)
		}
	}
	return index
}

func unicodedata_UCD_east_asian_width_impl(self *UCD, chr rune) string {
	c := chr
	index := int(_PyUnicode_Database_Records[_getrecord_ex(c)].EastAsianWidth)
	if UCD_Check(self) {
		old := get_old_record(self, c)
		if old.CategoryChanged == 0 {
			index = 0 /* unassigned */
		} else if old.EastAsianWidthChanged != 0xFF {
			index = int(old.EastAsianWidthChanged)
		}
	}
	return _PyUnicode_EastAsianWidthNames[index]
}

// For Hangul decomposition
const (
	SBase  = 0xAC00
	LBase  = 0x1100
	VBase  = 0x1161
	TBase  = 0x11A7
	LCount = 19
	VCount = 21
	TCount = 28
	NCount = VCount * TCount
	SCount = LCount * NCount
)

func unicodedata_UCD_decomposition_impl(self *UCD, chr rune) string {
	code := int(chr)

	if UCD_Check(self) {
		old := get_old_record(self, chr)
		if old.CategoryChanged == 0 {
			return "" /* unassigned */
		}
	}

	// Hangul Decomposition.
	// See section 3.12.2, "Hangul Syllable Decomposition"
	// https://www.unicode.org/versions/latest/core-spec/chapter-3/#G56669
	if SBase <= code && code < SBase+SCount {
		SIndex := code - SBase
		L := LBase + SIndex/NCount
		V := VBase + (SIndex%NCount)/TCount
		T := TBase + SIndex%TCount
		if T != TBase {
			return fmt.Sprintf("%04X %04X %04X", L, V, T)
		}
		return fmt.Sprintf("%04X %04X", L, V)
	}

	index := 0
	if code >= 0 && code < 0x110000 {
		index = packedU8(decomp_index1, code>>DECOMP_SHIFT)
		index = packedU16(decomp_index2, 2*((index<<DECOMP_SHIFT)+(code&((1<<DECOMP_SHIFT)-1))))
	}

	/* high byte is number of hex bytes (usually one or two), low byte
	   is prefix code (from*/
	count := int(packedU32(decomp_data, index*4) >> 8)

	prefixIndex := int(packedU32(decomp_data, index*4) & 255)

	/* copy prefix */
	var decomp strings.Builder
	decomp.WriteString(decomp_prefix[prefixIndex])

	for count > 0 {
		count--
		if decomp.Len() != 0 {
			decomp.WriteByte(' ')
		}
		index++
		fmt.Fprintf(&decomp, "%04X", packedU32(decomp_data, index*4))
	}
	return decomp.String()
}

func get_decomp_record(self *UCD, code rune) (index, prefix, count int) {
	if code >= 0x110000 || code < 0 {
		index = 0
	} else if UCD_Check(self) && get_old_record(self, code).CategoryChanged == 0 {
		/* unassigned in old version */
		index = 0
	} else {
		index = packedU8(decomp_index1, int(code)>>DECOMP_SHIFT)
		index = packedU16(decomp_index2, 2*((index<<DECOMP_SHIFT)+int(code&((1<<DECOMP_SHIFT)-1))))
	}

	/* high byte is number of hex bytes (usually one or two), low byte
	   is prefix code (from*/
	count = int(packedU32(decomp_data, index*4) >> 8)
	prefix = int(packedU32(decomp_data, index*4) & 255)

	index++
	return index, prefix, count
}

/* Small combining runs are usually cheaper with insertion sort. */
const CANONICAL_ORDERING_COUNTING_SORT_THRESHOLD = 20

func canonical_ordering_sort_insertion(data []rune, start, end int) {
	for i := start + 1; i < end; i++ {
		code := data[i]
		combining := _PyUnicode_Database_Records[_getrecord_ex(code)].Combining
		j := i

		for j > start {
			previous := data[j-1]
			if _PyUnicode_Database_Records[_getrecord_ex(previous)].Combining <= combining {
				break
			}
			data[j] = previous
			j--
		}
		if j != i {
			data[j] = code
		}
	}
}

func canonical_ordering_sort_counting(data []rune, start, end int, sortbuf []rune) {
	var counts [256]int
	runLength := end - start
	total := 0

	for i := start; i < end; i++ {
		code := data[i]
		combining := _PyUnicode_Database_Records[_getrecord_ex(code)].Combining
		counts[combining]++
	}

	for i := range counts {
		count := counts[i]
		counts[i] = total
		total += count
	}

	/* Reuse counts[] as the next output slot for each CCC. */
	for i := start; i < end; i++ {
		code := data[i]
		combining := _PyUnicode_Database_Records[_getrecord_ex(code)].Combining
		sortbuf[counts[combining]] = code
		counts[combining]++
	}
	for i := 0; i < runLength; i++ {
		data[start+i] = sortbuf[i]
	}
}

func nfd_nfkd(self *UCD, input []rune, k bool) []rune {
	var stack [20]rune
	stackptr := 0
	output := make([]rune, 0, len(input)+10)

	i := 0
	for i < len(input) {
		stack[stackptr] = input[i]
		stackptr++
		i++
		for stackptr != 0 {
			stackptr--
			code := stack[stackptr]
			// Hangul Decomposition.
			// See section 3.12.2, "Hangul Syllable Decomposition"
			// https://www.unicode.org/versions/latest/core-spec/chapter-3/#G56669
			if SBase <= code && code < SBase+SCount {
				SIndex := int(code) - SBase
				L := rune(LBase + SIndex/NCount)
				V := rune(VBase + (SIndex%NCount)/TCount)
				T := rune(TBase + SIndex%TCount)
				output = append(output, L, V)
				if T != TBase {
					output = append(output, T)
				}
				continue
			}
			/* normalization changes */
			if UCD_Check(self) {
				value := self.normalization(code)
				if value != 0 {
					stack[stackptr] = value
					stackptr++
					continue
				}
			}

			/* Other decompositions. */
			index, prefix, count := get_decomp_record(self, code)

			/* Copy character if it is not decomposable, or has a
			   compatibility decomposition, but we do NFD. */
			if count == 0 || (prefix != 0 && !k) {
				output = append(output, code)
				continue
			}
			/* Copy decomposition onto the stack, in reverse
			   order.  */
			for count != 0 {
				count--
				code = rune(packedU32(decomp_data, (index+count)*4))
				stack[stackptr] = code
				stackptr++
			}
		}
	}

	/* Sort each consecutive combining-character run canonically. */
	i = 0
	for i < len(output) {
		ch := output[i]
		prev := _PyUnicode_Database_Records[_getrecord_ex(ch)].Combining
		if prev == 0 {
			i++
			continue
		}

		runStart := i
		i++
		needsSort := false
		for i < len(output) {
			ch = output[i]
			cur := _PyUnicode_Database_Records[_getrecord_ex(ch)].Combining
			if cur == 0 {
				break
			}
			if prev > cur {
				needsSort = true
			}
			prev = cur
			i++
		}
		if !needsSort {
			continue
		}

		runLength := i - runStart
		if runLength < CANONICAL_ORDERING_COUNTING_SORT_THRESHOLD {
			canonical_ordering_sort_insertion(output, runStart, i)
			continue
		}

		sortbuf := make([]rune, runLength)
		canonical_ordering_sort_counting(output, runStart, i, sortbuf)
	}
	return output
}

func find_nfc_index(nfc []reindex, code rune) int {
	for index := 0; nfc[index].Start != 0; index++ {
		start := nfc[index].Start
		if int(code) < start {
			return -1
		}
		if int(code) <= start+nfc[index].Count {
			delta := int(code) - start
			return nfc[index].Index + delta
		}
	}
	return -1
}

func nfc_nfkc(self *UCD, input []rune, k bool) []rune {
	result := nfd_nfkd(self, input, k)
	data := result
	lenInput := len(data)

	/* We allocate a buffer for the output.
	   If we find that we made no changes, we still return
	   the NFD result. */
	output := make([]rune, lenInput)
	i, o := 0, 0
	var skipped [20]int
	cskipped := 0

	for i < lenInput {
		wasSkipped := false
		for index := 0; index < cskipped; index++ {
			if skipped[index] == i {
				/* *i character is skipped.
				   Remove from list. */
				skipped[index] = skipped[cskipped-1]
				cskipped--
				i++
				wasSkipped = true
				break
			}
		}
		if wasSkipped {
			continue
		}

		/* Hangul Composition. We don't need to check for <LV,T>
		   pairs, since we always have decomposed data. */
		code := data[i]
		if LBase <= code && code < LBase+LCount &&
			i+1 < lenInput &&
			VBase <= data[i+1] &&
			data[i+1] < VBase+VCount {
			/* check L character is a modern leading consonant (0x1100 ~ 0x1112)
			   and V character is a modern vowel (0x1161 ~ 0x1175). */
			LIndex := int(code) - LBase
			VIndex := int(data[i+1]) - VBase
			code = rune(SBase + (LIndex*VCount+VIndex)*TCount)
			i += 2
			if i < lenInput && TBase < data[i] && data[i] < TBase+TCount {
				/* check T character is a modern trailing consonant
				   (0x11A8 ~ 0x11C2). */
				code += data[i] - TBase
				i++
			}
			output[o] = code
			o++
			continue
		}

		/* code is still input[i] here */
		f := find_nfc_index(nfc_first, code)
		if f == -1 {
			output[o] = code
			o++
			i++
			continue
		}
		/* Find next unblocked character. */
		i1 := i + 1
		comb := 0
		/* output base character for now; might be updated later. */
		output[o] = data[i]
		for i1 < lenInput {
			code1 := data[i1]
			comb1 := int(_PyUnicode_Database_Records[_getrecord_ex(code1)].Combining)
			if comb != 0 {
				if comb1 == 0 {
					break
				}
				if comb >= comb1 {
					/* Character is blocked. */
					i1++
					continue
				}
			}
			l := find_nfc_index(nfc_last, code1)
			/* i1 cannot be combined with i. If i1
			   is a starter, we don't need to look further.
			   Otherwise, record the combining class. */
			if l == -1 {
				if comb1 == 0 {
					break
				}
				comb = comb1
				i1++
				continue
			}
			index := f*TOTAL_LAST + l
			index1 := packedU16(comp_index, 2*(index>>COMP_SHIFT))
			code = rune(packedU32(comp_data, ((index1<<COMP_SHIFT)+(index&((1<<COMP_SHIFT)-1)))*4))
			if code == 0 {
				if comb1 == 0 {
					break
				}
				comb = comb1
				i1++
				continue
			}

			/* Replace the original character. */
			output[o] = code
			/* Mark the second character unused. */
			skipped[cskipped] = i1
			cskipped++
			i1++
			f = find_nfc_index(nfc_first, output[o])
			if f == -1 {
				break
			}
		}
		/* Output character was already written.
		   Just advance the indices. */
		o++
		i++
	}
	if o == lenInput {
		/* No changes. Return original string. */
		return result
	}
	return output[:o]
}

// This needs to match the logic in makeunicodedata.py
// which constructs the quickcheck data.
type QuickcheckResult int

const (
	YES   QuickcheckResult = 0
	MAYBE QuickcheckResult = 1
	NO    QuickcheckResult = 2
)

func isASCII(input []rune) bool {
	for _, ch := range input {
		if ch >= 0x80 {
			return false
		}
	}
	return true
}

/* Run the Unicode normalization "quickcheck" algorithm. */
func is_normalized_quickcheck(self *UCD, input []rune, nfc, k, yesOnly bool) QuickcheckResult {
	/* UCD 3.2.0 is requested, quickchecks must be disabled. */
	if UCD_Check(self) {
		return MAYBE
	}

	if isASCII(input) {
		return YES
	}

	prevCombining := uint8(0)

	/* The two quickcheck bits at this shift have type QuickcheckResult. */
	quickcheckShift := 0
	if nfc {
		quickcheckShift += 4
	}
	if k {
		quickcheckShift += 2
	}

	result := YES /* certainly normalized, unless we find something */

	i := 0
	for i < len(input) {
		ch := input[i]
		i++
		record := _PyUnicode_Database_Records[_getrecord_ex(ch)]

		combining := record.Combining
		if combining != 0 && prevCombining > combining {
			return NO /* non-canonical sort order, not normalized */
		}
		prevCombining = combining

		quickcheckWhole := record.NormalizationQuickCheck
		if yesOnly {
			if quickcheckWhole&(3<<quickcheckShift) != 0 {
				return MAYBE
			}
		} else {
			switch (quickcheckWhole >> quickcheckShift) & 3 {
			case uint8(NO):
				return NO
			case uint8(MAYBE):
				result = MAYBE /* this string might need normalization */
			}
		}
	}
	return result
}

var errInvalidNormalizationForm = errors.New("invalid normalization form")

func unicodedata_UCD_is_normalized_impl(self *UCD, form string, input []rune) (bool, error) {
	if len(input) == 0 {
		/* special case empty input strings. */
		return true, nil
	}

	nfc := false
	k := false

	if form == "NFC" {
		nfc = true
	} else if form == "NFKC" {
		nfc = true
		k = true
	} else if form == "NFD" {
		/* matches default values for `nfc` and `k` */
	} else if form == "NFKD" {
		k = true
	} else {
		return false, errInvalidNormalizationForm
	}

	m := is_normalized_quickcheck(self, input, nfc, k, false)

	if m == MAYBE {
		var cmp []rune
		if nfc {
			cmp = nfc_nfkc(self, input, k)
		} else {
			cmp = nfd_nfkd(self, input, k)
		}
		return slices.Equal(input, cmp), nil
	}
	return m == YES, nil
}

func unicodedata_UCD_normalize_impl(self *UCD, form string, input []rune) ([]rune, error) {
	if len(input) == 0 {
		/* Special case empty input strings, since resizing
		   them  later would cause internal errors. */
		return input, nil
	}

	if form == "NFC" {
		if is_normalized_quickcheck(self, input, true, false, true) == YES {
			return input, nil
		}
		return nfc_nfkc(self, input, false), nil
	}
	if form == "NFKC" {
		if is_normalized_quickcheck(self, input, true, true, true) == YES {
			return input, nil
		}
		return nfc_nfkc(self, input, true), nil
	}
	if form == "NFD" {
		if is_normalized_quickcheck(self, input, false, false, true) == YES {
			return input, nil
		}
		return nfd_nfkd(self, input, false), nil
	}
	if form == "NFKD" {
		if is_normalized_quickcheck(self, input, false, true, true) == YES {
			return input, nil
		}
		return nfd_nfkd(self, input, true), nil
	}
	return nil, errInvalidNormalizationForm
}

/* -------------------------------------------------------------------- */
/* unicode character name tables */

/* -------------------------------------------------------------------- */
/* database code (cut and pasted from the unidb package) */

var hangul_syllables = [][3]string{
	{"G", "A", ""},
	{"GG", "AE", "G"},
	{"N", "YA", "GG"},
	{"D", "YAE", "GS"},
	{"DD", "EO", "N"},
	{"R", "E", "NJ"},
	{"M", "YEO", "NH"},
	{"B", "YE", "D"},
	{"BB", "O", "L"},
	{"S", "WA", "LG"},
	{"SS", "WAE", "LM"},
	{"", "OE", "LB"},
	{"J", "YO", "LS"},
	{"JJ", "U", "LT"},
	{"C", "WEO", "LP"},
	{"K", "WE", "LH"},
	{"T", "WI", "M"},
	{"P", "YU", "B"},
	{"H", "EU", "BS"},
	{"", "YI", "S"},
	{"", "I", "SS"},
	{"", "", "NG"},
	{"", "", "J"},
	{"", "", "C"},
	{"", "", "K"},
	{"", "", "T"},
	{"", "", "P"},
	{"", "", "H"},
}

func find_prefix_id(code rune) int {
	for i := 0; i < len(derived_name_ranges); i++ {
		if code < derived_name_ranges[i].First {
			return -1
		}
		if code <= derived_name_ranges[i].Last {
			return derived_name_ranges[i].PrefixID
		}
	}
	return -1
}

/* macros used to determine if the given code point is in the PUA range that
 * we are using to store aliases and named sequences */
func IS_ALIAS(cp rune) bool { return cp >= aliases_start && cp < aliases_end }

func IS_NAMED_SEQ(cp rune) bool { return cp >= named_sequences_start && cp < named_sequences_end }

// DAWG decoding functions

func _dawg_decode_varint_unsigned(index int) (int, int) {
	res := 0
	shift := uint(0)
	for {
		byteValue := packedU8(packed_name_dawg, index)
		res |= (byteValue & 0x7f) << shift
		index++
		shift += 7
		if byteValue&0x80 == 0 {
			return index, res
		}
	}
}

func pyUpper(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

func _dawg_match_edge(name string, namelen, size, labelOffset, namepos int) int {
	// This returns 1 if the edge matched, 0 if it didn't (but further edges
	// could match) and -1 if the name cannot match at all.
	if size > 1 && namepos+size > namelen {
		return 0
	}
	for i := 0; i < size; i++ {
		if packedU8(packed_name_dawg, labelOffset+i) != int(pyUpper(name[namepos+i])) {
			if i > 0 {
				return -1 // cannot match at all
			}
			return 0
		}
	}
	return 1
}

func _dawg_decode_node(nodeOffset int) (int, bool) {
	nodeOffset, num := _dawg_decode_varint_unsigned(nodeOffset)
	return nodeOffset, num&1 != 0
}

func _dawg_node_is_final(nodeOffset int) bool {
	_, num := _dawg_decode_varint_unsigned(nodeOffset)
	return num&1 != 0
}

func _dawg_node_descendant_count(nodeOffset int) int {
	_, num := _dawg_decode_varint_unsigned(nodeOffset)
	return num >> 1
}

func _dawg_decode_edge(isFirstEdge bool, prevTargetNodeOffset, edgeOffset int) (lastEdge, size, labelOffset, targetNodeOffset int) {
	edgeOffset, num := _dawg_decode_varint_unsigned(edgeOffset)
	if num == 0 && isFirstEdge {
		return -1, 0, 0, 0 // trying to decode past a final node without outgoing edges
	}
	lastEdge = num & 1
	num >>= 1
	lenIsOne := num & 1
	num >>= 1
	targetNodeOffset = prevTargetNodeOffset + num
	if lenIsOne != 0 {
		size = 1
	} else {
		size = packedU8(packed_name_dawg, edgeOffset)
		edgeOffset++
	}
	labelOffset = edgeOffset
	return lastEdge, size, labelOffset, targetNodeOffset
}

func _lookup_dawg_packed(name string) int {
	namelen := len(name)
	stringpos := 0
	nodeOffset := 0
	result := 0 // this is the number of final nodes that we skipped to match name
	for stringpos < namelen {
		edgeOffset, final := _dawg_decode_node(nodeOffset)
		prevTargetNodeOffset := edgeOffset
		isFirstEdge := true
		for {
			lastEdge, size, labelOffset, targetNodeOffset := _dawg_decode_edge(
				isFirstEdge, prevTargetNodeOffset, edgeOffset)
			if lastEdge == -1 {
				return -1
			}
			isFirstEdge = false
			prevTargetNodeOffset = targetNodeOffset
			matched := _dawg_match_edge(name, namelen, size, labelOffset, stringpos)
			if matched == -1 {
				return -1
			}
			if matched != 0 {
				if final {
					result++
				}
				stringpos += size
				nodeOffset = targetNodeOffset
				break
			}
			if lastEdge != 0 {
				return -1
			}
			result += _dawg_node_descendant_count(targetNodeOffset)
			edgeOffset = labelOffset + size
		}
	}
	if _dawg_node_is_final(nodeOffset) {
		return result
	}
	return -1
}

func _inverse_dawg_lookup(buffer []byte, pos int) bool {
	buflen := len(buffer)
	nodeOffset := 0
	bufpos := 0
	for {
		edgeOffset, final := _dawg_decode_node(nodeOffset)

		if final {
			if pos == 0 {
				if bufpos+1 == buflen {
					return false
				}
				buffer[bufpos] = 0
				return true
			}
			pos--
		}
		prevTargetNodeOffset := edgeOffset
		isFirstEdge := true
		for {
			lastEdge, size, labelOffset, targetNodeOffset := _dawg_decode_edge(
				isFirstEdge, prevTargetNodeOffset, edgeOffset)
			if lastEdge == -1 {
				return false
			}
			isFirstEdge = false
			prevTargetNodeOffset = targetNodeOffset

			descendantCount := _dawg_node_descendant_count(targetNodeOffset)
			if pos < descendantCount {
				if bufpos+size >= buflen {
					return false // buffer overflow
				}
				for i := 0; i < size; i++ {
					buffer[bufpos] = packed_name_dawg[labelOffset]
					bufpos++
					labelOffset++
				}
				nodeOffset = targetNodeOffset
				break
			} else if lastEdge == 0 {
				pos -= descendantCount
				edgeOffset = labelOffset + size
			} else {
				return false
			}
		}
	}
}

func cString(buffer []byte) string {
	end := 0
	for end < len(buffer) && buffer[end] != 0 {
		end++
	}
	return string(buffer[:end])
}

func _getucname(self *UCD, code rune, buffer []byte, withAliasAndSeq bool) bool {
	/* Find the name associated with the given code point.
	 * If withAliasAndSeq is true, check for names in the Private Use Area 15
	 * that we are using for aliases and named sequences. */
	buflen := len(buffer)

	if code < 0 || code >= 0x110000 {
		return false
	}

	/* XXX should we just skip all the code points in the PUAs here? */
	if !withAliasAndSeq && (IS_ALIAS(code) || IS_NAMED_SEQ(code)) {
		return false
	}

	if UCD_Check(self) {
		/* in 3.2.0 there are no aliases and named sequences */
		if IS_ALIAS(code) || IS_NAMED_SEQ(code) {
			return false
		}
		old := get_old_record(self, code)
		if old.CategoryChanged == 0 {
			/* unassigned */
			return false
		}
	}

	prefixid := find_prefix_id(code)
	if prefixid == 0 {
		/* Hangul syllable. */
		SIndex := int(code) - SBase
		L := SIndex / NCount
		V := (SIndex % NCount) / TCount
		T := SIndex % TCount

		if buflen < 27 {
			/* Worst case: HANGUL SYLLABLE <10chars>. */
			return false
		}
		pos := copy(buffer, "HANGUL SYLLABLE ")
		pos += copy(buffer[pos:], hangul_syllables[L][0])
		pos += copy(buffer[pos:], hangul_syllables[V][1])
		pos += copy(buffer[pos:], hangul_syllables[T][2])
		buffer[pos] = 0
		return true
	}

	if prefixid > 0 {
		prefix := derived_name_prefixes[prefixid]
		name := fmt.Sprintf("%s%04X", prefix, code)
		if len(name) >= buflen {
			return false
		}
		copy(buffer, name)
		buffer[len(name)] = 0
		return true
	}

	/* get position of codepoint in order of names in the dawg */
	offset := packedU8(dawg_codepoint_to_pos_index1, int(code)>>DAWG_CODEPOINT_TO_POS_SHIFT)
	offset = packedU16(dawg_codepoint_to_pos_index2, 2*((offset<<DAWG_CODEPOINT_TO_POS_SHIFT)+int(code&((1<<DAWG_CODEPOINT_TO_POS_SHIFT)-1))))
	if offset == DAWG_CODEPOINT_TO_POS_NOTFOUND {
		return false
	}

	return _inverse_dawg_lookup(buffer, offset)
}

func capi_getucname(code rune, buffer []byte, withAliasAndSeq bool) bool {
	return _getucname(nil, code, buffer, withAliasAndSeq)
}

func pyOSStrnicmp(a, b string, n int) int {
	for i := 0; i < n; i++ {
		var ca, cb byte
		if i < len(a) {
			ca = pyUpper(a[i])
		}
		if i < len(b) {
			cb = pyUpper(b[i])
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		if ca == 0 {
			return 0
		}
	}
	return 0
}

func find_syllable(str string, count, column int) (length, position int) {
	length = -1
	position = -1
	for i := 0; i < count; i++ {
		s := hangul_syllables[i][column]
		len1 := len(s)
		if len1 <= length {
			continue
		}
		if pyOSStrnicmp(str, s, len1) == 0 {
			length = len1
			position = i
		}
	}
	if length == -1 {
		length = 0
	}
	return length, position
}

func _check_alias_and_seq(code rune, withNamedSeq bool) (rune, bool) {
	/* check if named sequences are allowed */
	if !withNamedSeq && IS_NAMED_SEQ(code) {
		return code, false
	}
	/* if the code point is in the PUA range that we use for aliases,
	 * convert it to obtain the right code point */
	if IS_ALIAS(code) {
		code = rune(packedU32(name_aliases, int(code-aliases_start)*4))
	}
	return code, true
}

func parse_hex_code(name string, namelen int) rune {
	if namelen < 4 || namelen > 6 {
		return -1
	}
	if name[0] == '0' {
		return -1
	}
	v := 0
	for i := 0; i < namelen; i++ {
		v *= 16
		c := pyUpper(name[i])
		switch {
		case c >= '0' && c <= '9':
			v += int(c - '0')
		case c >= 'A' && c <= 'F':
			v += int(c - 'A' + 10)
		default:
			return -1
		}
	}
	if v > 0x10ffff {
		return -1
	}
	return rune(v)
}

func _getcode(name string, namelen int) (rune, bool) {
	/* Return the code point associated with the given name.
	 * Named aliases are not resolved, they are returned as a code point in the
	 * PUA */

	i := 0
	prefixlen := 0
	for ; i < len(derived_name_prefixes); i++ {
		prefix := derived_name_prefixes[i]
		prefixlen = len(prefix)
		if len(name) >= prefixlen && pyOSStrnicmp(name, prefix, prefixlen) == 0 {
			break
		}
	}

	if i == 0 {
		/* Hangul syllables. */
		length, L := 0, -1
		V, T := -1, -1
		pos := 16
		length, L = find_syllable(name[pos:], LCount, 0)
		pos += length
		length, V = find_syllable(name[pos:], VCount, 1)
		pos += length
		length, T = find_syllable(name[pos:], TCount, 2)
		pos += length
		if L != -1 && V != -1 && T != -1 && pos == namelen {
			return rune(SBase + (L*VCount+V)*TCount + T), true
		}
		/* Otherwise, it's an illegal syllable name. */
		return 0, false
	}

	if i < len(derived_name_prefixes) {
		v := parse_hex_code(name[prefixlen:], namelen-prefixlen)
		if find_prefix_id(v) != i {
			return 0, false
		}
		return v, true
	}

	position := _lookup_dawg_packed(name[:namelen])
	if position < 0 {
		return 0, false
	}
	return rune(packedU32(dawg_pos_to_codepoint, position*4)), true
}

func capi_getcode(name string, namelen int, withNamedSeq bool) (rune, bool) {
	code, ok := _getcode(name, namelen)
	if !ok {
		return 0, false
	}
	return _check_alias_and_seq(code, withNamedSeq)
}

/* -------------------------------------------------------------------- */
/* Python bindings */

func unicodedata_UCD_name_impl(self *UCD, chr rune) (string, bool) {
	name := make([]byte, NAME_MAXLEN+1)

	if !_getucname(self, chr, name, false) {
		return "", false
	}
	return cString(name), true
}

func unicodedata_UCD_lookup_impl(self *UCD, name string) ([]rune, bool) {
	nameLength := len(name)
	if nameLength > NAME_MAXLEN {
		return nil, false
	}

	code, ok := _getcode(name, nameLength)
	if !ok {
		return nil, false
	}
	if UCD_Check(self) {
		/* in 3.2.0 there are no aliases and named sequences */
		if IS_ALIAS(code) || IS_NAMED_SEQ(code) {
			return nil, false
		}
	}
	/* check if code is in the PUA range that we use for named sequences
	   and convert it */
	if IS_NAMED_SEQ(code) {
		index := int(code - named_sequences_start)
		seq := named_sequences[index]
		out := make([]rune, seq.SeqLen)
		for i := range out {
			out[i] = rune(seq.Seq[i])
		}
		return out, true
	}
	if IS_ALIAS(code) {
		code = rune(packedU32(name_aliases, int(code-aliases_start)*4))
	}
	return []rune{code}, true
}
