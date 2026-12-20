// The tables of Modules/unicodedata_db.h and Modules/unicodename_db.h of
// CPython 3.15.3 (zunicodedata_db.go and zunicodename_db.go, which
// tools/ucdgen generates from them), exported for the unicodedata module:
// internal/vm's unicodedatamodule.go translates Modules/unicodedata.c, which
// includes the two headers in C. Each name is the C name with its first
// letter in upper case and without a leading underscore (Go exports only
// such names); the tables that tools/ucdgen packs into strings are
// functions that return the element at an index, the others are variables,
// which nothing changes.
//
// orochi: this package's own translation of unicodedata.c (unicodedata.go,
// over runes and Go strings) is what the parser uses: it runs before there
// are objects, where CPython's parser calls unicodedata.normalize and the
// unicode-escape decoder the module's _ucnhash_CAPI capsule.

package pyunicode

/* unicodedata_db.h */

// DatabaseRecord is unicodedata.c's _PyUnicode_DatabaseRecord.
type DatabaseRecord = _PyUnicode_DatabaseRecord

// ChangeRecord is unicodedata.c's change_record.
type ChangeRecord = changeRecord

// Reindex is struct reindex.
type Reindex = reindex

// SHIFT is the shift of index1 and index2.
const SHIFT = unicodedata_SHIFT

// PyUnicode_Database_Records returns _PyUnicode_Database_Records[i].
func PyUnicode_Database_Records(i int) *DatabaseRecord { return &_PyUnicode_Database_Records[i] }

// Nfc_first and Nfc_last are the reindexings of the first and last
// characters of the canonical compositions, ending with a zero entry.
var (
	Nfc_first = nfc_first
	Nfc_last  = nfc_last
)

// PyUnicode_CategoryNames, PyUnicode_BidirectionalNames and
// PyUnicode_EastAsianWidthNames are _PyUnicode_CategoryNames,
// _PyUnicode_BidirectionalNames and _PyUnicode_EastAsianWidthNames, which
// end with an empty string where C's arrays end with NULL.
var (
	PyUnicode_CategoryNames       = _PyUnicode_CategoryNames
	PyUnicode_BidirectionalNames  = _PyUnicode_BidirectionalNames
	PyUnicode_EastAsianWidthNames = _PyUnicode_EastAsianWidthNames
)

// PyUnicode_GraphemeBreakNames and PyUnicode_IndicConjunctBreakNames are
// _PyUnicode_GraphemeBreakNames and _PyUnicode_IndicConjunctBreakNames,
// which end with an empty string where C's arrays end with NULL.
var (
	PyUnicode_GraphemeBreakNames      = _PyUnicode_GraphemeBreakNames
	PyUnicode_IndicConjunctBreakNames = _PyUnicode_IndicConjunctBreakNames
)

// Block is _PyUnicode_Block.
type Block = _PyUnicode_Block

// PyUnicode_BlockNames and PyUnicode_Blocks are _PyUnicode_BlockNames and
// _PyUnicode_Blocks.
var (
	PyUnicode_BlockNames = _PyUnicode_BlockNames
	PyUnicode_Blocks     = _PyUnicode_Blocks
)

// Decomp_prefix is decomp_prefix (its last entry is C's NULL).
var Decomp_prefix = decomp_prefix

// Index1 returns index1[i].
func Index1(i int) int { return packedU16(unicodedata_index1, 2*i) }

// Index2 returns index2[i].
func Index2(i int) int { return packedU16(unicodedata_index2, 2*i) }

// Decomp_data returns decomp_data[i].
func Decomp_data(i int) uint32 { return packedU32(decomp_data, 4*i) }

// Decomp_index1 returns decomp_index1[i].
func Decomp_index1(i int) int { return packedU8(decomp_index1, i) }

// Decomp_index2 returns decomp_index2[i].
func Decomp_index2(i int) int { return packedU16(decomp_index2, 2*i) }

// Comp_index returns comp_index[i].
func Comp_index(i int) int { return packedU16(comp_index, 2*i) }

// Comp_data returns comp_data[i].
func Comp_data(i int) uint32 { return packedU32(comp_data, 4*i) }

// Get_change_3_2_0 returns the change record of the code point n in
// Unicode 3.2.0 (get_change_3_2_0).
func Get_change_3_2_0(n rune) *ChangeRecord { return get_change_3_2_0(n) }

// Normalization_3_2_0 returns the code point that n decomposes to in
// Unicode 3.2.0 where that differs from the current database, or 0
// (normalization_3_2_0).
func Normalization_3_2_0(n rune) rune { return normalization_3_2_0(n) }

/* unicodename_db.h */

// NamedSequence is named_sequence.
type NamedSequence = namedSequence

// DerivedNameRange is derived_name_range.
type DerivedNameRange = derivedNameRange

// The private use area code points that stand for the aliases and the
// named sequences: aliases_start, aliases_end, named_sequences_start and
// named_sequences_end.
const (
	Aliases_start         = aliases_start
	Aliases_end           = aliases_end
	Named_sequences_start = named_sequences_start
	Named_sequences_end   = named_sequences_end
)

// Packed_name_dawg returns packed_name_dawg[i].
func Packed_name_dawg(i int) byte { return packed_name_dawg[i] }

// Dawg_pos_to_codepoint returns dawg_pos_to_codepoint[i].
func Dawg_pos_to_codepoint(i int) uint32 { return packedU32(dawg_pos_to_codepoint, 4*i) }

// Dawg_codepoint_to_pos_index1 returns dawg_codepoint_to_pos_index1[i].
func Dawg_codepoint_to_pos_index1(i int) int { return packedU8(dawg_codepoint_to_pos_index1, i) }

// Dawg_codepoint_to_pos_index2 returns dawg_codepoint_to_pos_index2[i].
func Dawg_codepoint_to_pos_index2(i int) int {
	return packedU16(dawg_codepoint_to_pos_index2, 2*i)
}

// Name_aliases returns name_aliases[i].
func Name_aliases(i int) uint32 { return packedU32(name_aliases, 4*i) }

// Named_sequences is named_sequences.
var Named_sequences = named_sequences

// Derived_name_ranges and Derived_name_prefixes are derived_name_ranges
// and derived_name_prefixes.
var (
	Derived_name_ranges   = derived_name_ranges
	Derived_name_prefixes = derived_name_prefixes
)
