// Translates jiter's src/py_string_cache.rs: the strs that JSON texts have
// again and again are made once.

package pydantic

import (
	"hash/maphash"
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

// stringCacheSize is the number of slots of a cache, a power of two. orochi:
// the crate has 16,384 slots of a cache for all threads; a Go program can have
// many interpreters, and each has a cache of its own.
const stringCacheSize = 4096

// stringCache holds strs of 2 to 63 bytes of UTF-8 by their hash. Only one
// parse uses it at a time: it holds the GIL, and no Python code runs in it.
type stringCache struct {
	seed    maphash.Seed
	entries [stringCacheSize]stringCacheEntry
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
		st = &jsonParseState{strings: &stringCache{seed: maphash.MakeSeed()}}
		jsonSlot.Set(ts, st)
	}
	return st
}

// get returns the str of the UTF-8 u, which has 2 to 63 bytes.
func (c *stringCache) get(ts *TS, u string, ascii bool) Value {
	hash := maphash.String(c.seed, u)
	first := int(hash % stringCacheSize)
	slot := first
	// Up to five slots in a row are looked at for the str or for an empty
	// slot; when there is neither, the str takes the place of the first.
	for i := first; i < min(first+5, stringCacheSize); i++ {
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
	c.entries[slot] = stringCacheEntry{hash: hash, str: vm.ObjectOf[vm.StrObject](v)}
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
// from the cache if mode says so.
func newPyString(ts *TS, s string, mode stringCacheMode) Value {
	if mode == cacheStringsAll {
		return jsonParseStateOf(ts).strings.cachedStr(ts, s, false)
	}
	return newStrUTF8(ts, s, false)
}

// newStrUTF8 returns the str of the valid UTF-8 u, which it copies: NULL only
// with an exception set. ascii says that all bytes are known to be below 0x80.
func newStrUTF8(ts *TS, u string, ascii bool) Value {
	var top byte // the largest byte tells the width of the largest character
	n := len(u)
	if !ascii {
		for _, c := range []byte(u) {
			top = max(top, c)
			if c&0xC0 == 0x80 {
				n-- // not the first byte of a character
			}
		}
	}
	if n <= 1 {
		if n == 0 {
			return vm.PyUnicode_FromString("")
		}
		var r [1]uint32
		fillUTF8(r[:], u)
		return vm.PyUnicode_FromOrdinal(ts, rune(r[0]))
	}
	maxchar := rune(utf8.MaxRune)
	switch {
	case top < 0x80:
		maxchar = 0x7F
	case top < 0xC4:
		maxchar = 0xFF
	case top < 0xF0:
		maxchar = 0xFFFF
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
