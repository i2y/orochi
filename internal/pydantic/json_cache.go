// Translates jiter's src/py_string_cache.rs: the strs that JSON texts have
// again and again are made once.

package pydantic

import (
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

const stringCacheError = "Invalid string cache mode, should be `'all'`, '`keys`', `'none`' or a `bool`"

// extractStringCacheMode is StringCacheMode::extract.
func extractStringCacheMode(ts *TS, v Value) (stringCacheMode, bool) {
	if vm.PyBool_Check(v) {
		if vm.Is(v, vm.Py_True) {
			return cacheStringsAll, true
		}
		return cacheStringsNone, true
	}
	mode, ok := extractStr(ts, v)
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, stringCacheError)
		return 0, false
	}
	switch mode {
	case "all":
		return cacheStringsAll, true
	case "keys":
		return cacheStringsKeys, true
	case "none":
		return cacheStringsNone, true
	}
	vm.PyErr_SetString(ts, vm.PyExc_ValueError, stringCacheError)
	return 0, false
}

const partialModeError = "Invalid partial mode, should be `'off'`, `'on'`, `'trailing-strings'` or a `bool`"

// extractPartialMode is PartialMode::extract.
func extractPartialMode(ts *TS, v Value) (partialMode, bool) {
	if vm.PyBool_Check(v) {
		if vm.Is(v, vm.Py_True) {
			return partialOn, true
		}
		return partialOff, true
	}
	mode, ok := extractStr(ts, v)
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, partialModeError)
		return 0, false
	}
	switch mode {
	case "off":
		return partialOff, true
	case "on":
		return partialOn, true
	case "trailing-strings":
		return partialTrailingStrings, true
	}
	vm.PyErr_SetString(ts, vm.PyExc_ValueError, partialModeError)
	return 0, false
}

// A cache has cacheMinSlots slots at first and grows to cacheMaxSlots, both
// powers of two, as it fills. orochi: the crate has one cache of 16,384 slots
// for all threads; a Go program can have many interpreters, and each has a
// cache of its own.
const (
	cacheMinSlots = 1 << 10
	cacheMaxSlots = 1 << 14
)

// stringCache holds strs of 2 to 63 bytes of UTF-8 by their hash. Only one
// parse uses it at a time: it holds the GIL, and no Python code runs in it.
type stringCache struct {
	seed    uint64
	entries []stringCacheEntry
	used    int // how many entries have a str
}

func newStringCache() *stringCache {
	return &stringCache{seed: rand.Uint64(), entries: make([]stringCacheEntry, cacheMinSlots)}
}

// cacheProbes is how many slots in a row can have a str.
const cacheProbes = 5

// grow doubles the slots. A str whose slots are all taken is dropped.
func (c *stringCache) grow() {
	old := c.entries
	c.entries, c.used = make([]stringCacheEntry, 2*len(old)), 0
	for _, e := range old {
		if e.str == nil {
			continue
		}
		first := int(e.hash % uint64(len(c.entries)))
		for i := first; i < min(first+cacheProbes, len(c.entries)); i++ {
			if c.entries[i].str == nil {
				c.entries[i] = e
				c.used++
				break
			}
		}
	}
}

type stringCacheEntry struct {
	hash uint64
	str  *vm.StrObject
}

// jsonParseState is what the JSON parses of an interpreter keep between them.
type jsonParseState struct {
	strings *stringCache
	// items is the stack of the items of the lists that a parse makes. A
	// parse takes it from here and puts it back.
	items []Value
}

var jsonSlot = vm.NewInterpSlot[jsonParseState]()

func jsonParseStateOf(ts *TS) *jsonParseState {
	st := jsonSlot.Get(ts)
	if st == nil {
		st = &jsonParseState{strings: newStringCache()}
		jsonSlot.Set(ts, st)
	}
	return st
}

// cacheHash returns the hash of u, which has 2 to 63 bytes, for the cache: it
// takes less time than maphash. Texts with the same hash only take the place
// of each other, so it need not withstand somebody who looks for them.
func cacheHash(seed uint64, u string) uint64 {
	const k = 0x9E3779B97F4A7C15
	b := bytesOf(u)
	h := seed ^ uint64(len(b))
	for len(b) > 8 {
		hi, lo := bits.Mul64(h^binary.LittleEndian.Uint64(b), k)
		h = hi ^ lo
		b = b[8:]
	}
	var last uint64
	switch {
	case len(b) == 8:
		last = binary.LittleEndian.Uint64(b)
	case len(b) >= 4:
		last = uint64(binary.LittleEndian.Uint32(b)) | uint64(binary.LittleEndian.Uint32(b[len(b)-4:]))<<32
	case len(b) >= 2:
		last = uint64(binary.LittleEndian.Uint16(b)) | uint64(b[len(b)-1])<<16
	case len(b) == 1:
		last = uint64(b[0])
	}
	hi, lo := bits.Mul64(h^last, k)
	return hi ^ lo
}

// get returns the str of the UTF-8 u, which has 2 to 63 bytes.
func (c *stringCache) get(ts *TS, u string, ascii bool) Value {
	hash := cacheHash(c.seed, u)
	first := int(hash % uint64(len(c.entries)))
	slot := first
	// Up to five slots in a row are looked at for the str or for an empty
	// slot; when there is neither, the str takes the place of the first.
	for i := first; i < min(first+cacheProbes, len(c.entries)); i++ {
		e := &c.entries[i]
		if e.str == nil {
			slot = i
			break
		}
		if e.hash == hash && strEqualsUTF8(e.str, u) {
			return vm.ValueOf(e.str)
		}
	}
	v := newStrUTF8(ts, u, ascii)
	if v.IsNULL() {
		return v
	}
	if c.entries[slot].str == nil {
		c.used++
	}
	c.entries[slot] = stringCacheEntry{hash: hash, str: vm.ObjectOf[vm.StrObject](v)}
	if c.used > len(c.entries)/2 && len(c.entries) < cacheMaxSlots {
		c.grow()
	}
	return v
}

// strEqualsUTF8 reports whether s is the text of the UTF-8 u.
func strEqualsUTF8(s *vm.StrObject, u string) bool {
	if vm.PyUnicode_IS_ASCII(s) {
		return vm.PyUnicode_AsUTF8(s) == u
	}
	n := vm.PyUnicode_GET_LENGTH(s)
	i := 0
	for _, r := range u {
		if i >= n || vm.PyUnicode_READ_CHAR(s, i) != r {
			return false
		}
		i++
	}
	return i == n
}

// cachedStr is guarded_py_string: the str of the UTF-8 u, from the cache when
// it is of a size for it.
func (c *stringCache) cachedStr(ts *TS, u string, ascii bool) Value {
	if len(u) >= 2 && len(u) < 64 {
		return c.get(ts, u, ascii)
	}
	return newStrUTF8(ts, u, ascii)
}

// newPyString is new_py_string of src/tools.rs: the str of the valid UTF-8 s,
// from the cache if mode says so. ascii says that all bytes are known to be
// below 0x80.
func newPyString(ts *TS, s string, ascii bool, mode stringCacheMode) Value {
	if mode == cacheStringsAll {
		return jsonParseStateOf(ts).strings.cachedStr(ts, s, ascii)
	}
	return newStrUTF8(ts, s, ascii)
}

// newStrUTF8 returns the str of the valid UTF-8 u, which it copies: NULL only
// with an exception set. ascii says that all bytes are known to be below 0x80.
func newStrUTF8(ts *TS, u string, ascii bool) Value {
	n, maxchar := len(u), rune(0x7F)
	if !ascii {
		n, maxchar = measureUTF8(u)
	}
	if n <= 1 {
		if n == 0 {
			return vm.PyUnicode_FromString("")
		}
		var r [1]uint32
		fillUTF8(r[:], u)
		return vm.PyUnicode_FromOrdinal(ts, rune(r[0]))
	}
	s := vm.PyUnicode_New(ts, n, maxchar)
	if s == nil {
		return vm.NULL
	}
	switch maxchar {
	case 0x7F:
		copy(vm.PyUnicode_1BYTE_DATA(s), u)
	case 0xFF:
		fillUTF8(vm.PyUnicode_1BYTE_DATA(s), u)
	case 0xFFFF:
		fillUTF8(vm.PyUnicode_2BYTE_DATA(s), u)
	default:
		fillUTF8(vm.PyUnicode_4BYTE_DATA(s), u)
	}
	return vm.ValueOf(s)
}

// measureUTF8 returns how many characters the valid UTF-8 u has, and the
// largest character of the narrowest str that can hold them.
func measureUTF8(u string) (int, rune) {
	const ones = 0x0101010101010101
	n := len(u)
	// The highest bit of a byte of these says whether a byte of u is 0x80 or
	// more, 0xC4 or more, 0xF0 or more.
	var high, wide, widest uint64
	i := 0
	for ; i+8 <= len(u); i += 8 {
		x := binary.LittleEndian.Uint64(bytesOf(u[i : i+8]))
		lead := x & (x << 1) & (ones << 7) // 11xxxxxx, the first byte of a character
		high |= x
		wide |= lead & (x<<2 | x<<3 | x<<4 | x<<5)
		widest |= lead & (x << 2) & (x << 3)
		n -= bits.OnesCount64(x & (ones << 7) &^ lead)
	}
	var top byte
	for ; i < len(u); i++ {
		top = max(top, u[i])
		if u[i]&0xC0 == 0x80 {
			n-- // not the first byte of a character
		}
	}
	switch {
	case top >= 0xF0 || widest != 0:
		return n, utf8.MaxRune
	case top >= 0xC4 || wide != 0:
		return n, 0xFFFF
	case top >= 0x80 || high&(ones<<7) != 0:
		return n, 0xFF
	}
	return n, 0x7F
}

// fillUTF8 decodes the valid UTF-8 u to out, which has room for just that.
func fillUTF8[T uint8 | uint16 | uint32](out []T, u string) {
	i := 0
	for j := range out {
		c := uint32(u[i])
		switch {
		case c < 0x80:
			i++
		case c < 0xE0:
			c = c&0x1F<<6 | uint32(u[i+1]&0x3F)
			i += 2
		case c < 0xF0:
			c = c&0x0F<<12 | uint32(u[i+1]&0x3F)<<6 | uint32(u[i+2]&0x3F)
			i += 3
		default:
			c = c&0x07<<18 | uint32(u[i+1]&0x3F)<<12 | uint32(u[i+2]&0x3F)<<6 | uint32(u[i+3]&0x3F)
			i += 4
		}
		out[j] = T(c)
	}
}

// jsonStr returns the str of the string v of a JSON tree.
func jsonStr(ts *TS, v *jiter.Value, mode stringCacheMode) Value {
	if mode == cacheStringsAll {
		return jsonParseStateOf(ts).strings.cachedStr(ts, v.Str(), v.ASCII())
	}
	return newStrUTF8(ts, v.Str(), v.ASCII())
}
