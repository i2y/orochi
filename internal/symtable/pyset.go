// Translated from CPython 3.14.6 Objects/setobject.c, Objects/unicodeobject.c
// (unicode_hash) and Python/pyhash.c (pysiphash): the string sets that
// Python/symtable.c iterates during analysis.
//
// orochi: the set holds only Go strings because symtable.c only puts
// identifiers in these sets. Its probing, resizing, copying and iteration
// follow CPython's, with PYTHONHASHSEED=0 (a zero SipHash key), so iteration
// order matches the CPython process used by the differential tests.

package symtable

import (
	"encoding/binary"
	"math/bits"

	"github.com/i2y/orochi/internal/gutf8"
)

const (
	pySetMinSize      = 8
	pySetLinearProbes = 9
	pySetPerturbShift = 5
)

type pySetEntry struct {
	key   string
	hash  int64
	state byte
}

const (
	pySetEmpty byte = iota
	pySetActive
	pySetDummy
)

// pySet is CPython's setobject.c table for exact unicode strings.
type pySet struct {
	table []pySetEntry
	fill  int
	used  int
	mask  uint64
}

func newPySet() *pySet {
	return &pySet{table: make([]pySetEntry, pySetMinSize), mask: pySetMinSize - 1}
}

func newPySetFrom(other *pySet) *pySet {
	s := newPySet()
	if other != nil {
		s.merge(other)
	}
	return s
}

// pep393Bytes returns the canonical compact unicode representation whose
// bytes CPython hashes: one, two or four little-endian bytes per code point,
// the width chosen by the largest code point.
func pep393Bytes(s string) []byte {
	maxr := rune(0)
	for r := range gutf8Runes(s) {
		if r > maxr {
			maxr = r
		}
	}
	width := 1
	if maxr > 0xFFFF {
		width = 4
	} else if maxr > 0xFF {
		width = 2
	}
	b := make([]byte, 0, gutf8.RuneCountInString(s)*width)
	for r := range gutf8Runes(s) {
		switch width {
		case 1:
			b = append(b, byte(r))
		case 2:
			b = append(b, byte(r), byte(r>>8))
		default:
			b = append(b, byte(r), byte(r>>8), byte(r>>16), byte(r>>24))
		}
	}
	return b
}

// gutf8Runes yields the code points of generalized UTF-8.
func gutf8Runes(s string) func(func(rune) bool) {
	return func(yield func(rune) bool) {
		for len(s) > 0 {
			r, n := gutf8.DecodeRuneInString(s)
			if !yield(r) {
				return
			}
			s = s[n:]
		}
	}
}

func sipRound(v0, v1, v2, v3 uint64) (uint64, uint64, uint64, uint64) {
	v0 += v1
	v1 = bits.RotateLeft64(v1, 13) ^ v0
	v2 += v3
	v3 = bits.RotateLeft64(v3, 16) ^ v2
	v0 = bits.RotateLeft64(v0, 32)
	v2 += v1
	v1 = bits.RotateLeft64(v1, 17) ^ v2
	v0 += v3
	v3 = bits.RotateLeft64(v3, 21) ^ v0
	v2 = bits.RotateLeft64(v2, 32)
	return v0, v1, v2, v3
}

// The notice of the SipHash code of Python/pyhash.c:
// **************************************************************************
// <MIT License>
// Copyright (c) 2013  Marek Majkowski <marek@popcount.org>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.
// </MIT License>
//
// Original location:
//    https://github.com/majek/csiphash/
//
// Solution inspired by code from:
//    Samuel Neves (supercop/crypto_auth/siphash24/little)
//    djb (supercop/crypto_auth/siphash24/little2)
//    Jean-Philippe Aumasson (https://131002.net/siphash/siphash24.c)
//
// Modified for Python by Christian Heimes:
//    - C89 / MSVC compatibility
//    - _rotl64() on Windows
//    - letoh64() fallback

// siphash13Zero is Python/pyhash.c's siphash13 with k0=k1=0.
func siphash13Zero(src []byte) uint64 {
	b := uint64(len(src)) << 56
	v0 := uint64(0x736f6d6570736575)
	v1 := uint64(0x646f72616e646f6d)
	v2 := uint64(0x6c7967656e657261)
	v3 := uint64(0x7465646279746573)
	in := src
	for len(in) >= 8 {
		mi := binary.LittleEndian.Uint64(in)
		in = in[8:]
		v3 ^= mi
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
		v0 ^= mi
	}
	var t uint64
	for i, c := range in {
		t |= uint64(c) << (8 * i)
	}
	b |= t
	v3 ^= b
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0 ^= b
	v2 ^= 0xff
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	return (v0 ^ v1) ^ (v2 ^ v3)
}

// pyHashString is unicode_hash of a str with PYTHONHASHSEED=0.
func pyHashString(s string) int64 {
	data := pep393Bytes(s)
	if len(data) == 0 {
		return 0
	}
	x := int64(siphash13Zero(data))
	if x == -1 {
		return -2
	}
	return x
}

func (s *pySet) lookkey(key string, hash int64) int {
	perturb := uint64(hash)
	mask := s.mask
	i := uint64(hash) & mask
	for {
		entry := i
		probes := 0
		if i+pySetLinearProbes <= mask {
			probes = pySetLinearProbes
		}
		for {
			ent := &s.table[entry]
			if ent.state == pySetEmpty {
				return int(entry)
			}
			if ent.state == pySetActive && ent.hash == hash && ent.key == key {
				return int(entry)
			}
			if probes == 0 {
				break
			}
			probes--
			entry++
		}
		perturb >>= pySetPerturbShift
		i = (i*5 + 1 + perturb) & mask
	}
}

func (s *pySet) Contains(key string) bool {
	ent := s.lookkey(key, pyHashString(key))
	return s.table[ent].state == pySetActive
}

func (s *pySet) Add(key string) bool {
	s.addEntry(key, pyHashString(key))
	return true
}

func (s *pySet) addEntry(key string, hash int64) {
restart:
	mask := s.mask
	i := uint64(hash) & mask
	freeslot := -1
	perturb := uint64(hash)
	var entry uint64
	for {
		entry = i
		probes := 0
		if i+pySetLinearProbes <= mask {
			probes = pySetLinearProbes
		}
		for {
			ent := &s.table[entry]
			if ent.state == pySetEmpty {
				goto foundUnusedOrDummy
			}
			if ent.state == pySetActive && ent.hash == hash && ent.key == key {
				return
			}
			if ent.state == pySetDummy {
				freeslot = int(entry)
			}
			if probes == 0 {
				break
			}
			probes--
			entry++
		}
		perturb >>= pySetPerturbShift
		i = (i*5 + 1 + perturb) & mask
	}

foundUnusedOrDummy:
	if freeslot >= 0 {
		if s.table[freeslot].state != pySetDummy {
			goto restart
		}
		s.used++
		s.table[freeslot].key = key
		s.table[freeslot].hash = hash
		s.table[freeslot].state = pySetActive
		return
	}
	s.fill++
	s.used++
	s.table[entry].key = key
	s.table[entry].hash = hash
	s.table[entry].state = pySetActive
	if uint64(s.fill)*5 < s.mask*3 {
		return
	}
	minused := s.used * 4
	if s.used > 50000 {
		minused = s.used * 2
	}
	s.resize(minused)
}

func (s *pySet) insertClean(table []pySetEntry, mask uint64, key string, hash int64) {
	perturb := uint64(hash)
	i := uint64(hash) & mask
	for {
		entry := i
		if table[entry].state == pySetEmpty {
			table[entry].key = key
			table[entry].hash = hash
			table[entry].state = pySetActive
			return
		}
		if i+pySetLinearProbes <= mask {
			for j := 0; j < pySetLinearProbes; j++ {
				entry++
				if table[entry].state == pySetEmpty {
					table[entry].key = key
					table[entry].hash = hash
					table[entry].state = pySetActive
					return
				}
			}
		}
		perturb >>= pySetPerturbShift
		i = (i*5 + 1 + perturb) & mask
	}
}

func (s *pySet) resize(minused int) {
	newsize := uint64(pySetMinSize)
	for newsize <= uint64(minused) {
		newsize <<= 1
	}
	oldtable := s.table
	newtable := make([]pySetEntry, newsize)
	newmask := newsize - 1
	if s.fill == s.used {
		for i := range oldtable {
			if oldtable[i].state == pySetActive {
				s.insertClean(newtable, newmask, oldtable[i].key, oldtable[i].hash)
			}
		}
	} else {
		for i := range oldtable {
			if oldtable[i].state == pySetActive {
				s.insertClean(newtable, newmask, oldtable[i].key, oldtable[i].hash)
			}
		}
		s.fill = s.used
	}
	s.table = newtable
	s.mask = newmask
}

// Discard removes key and reports whether it was present.
func (s *pySet) Discard(key string) bool {
	hash := pyHashString(key)
	i := s.lookkey(key, hash)
	ent := &s.table[i]
	if ent.state != pySetActive {
		return false
	}
	ent.key = ""
	ent.hash = -1
	ent.state = pySetDummy
	s.used--
	return true
}

// IterKeys returns the keys in the order of CPython's set iterator: table
// order, not insertion order.
func (s *pySet) IterKeys() []string {
	if s == nil {
		return nil
	}
	keys := make([]string, 0, s.used)
	for i := range s.table {
		if s.table[i].state == pySetActive {
			keys = append(keys, s.table[i].key)
		}
	}
	return keys
}

func (s *pySet) Len() int {
	if s == nil {
		return 0
	}
	return s.used
}

// merge is set_merge_lock_held: dst |= other, including the fast paths that
// determine the resulting table layout and therefore iteration order.
func (s *pySet) merge(other *pySet) {
	if other == nil || other.used == 0 || other == s {
		return
	}
	if uint64(s.fill+other.used)*5 >= s.mask*3 {
		s.resize((s.used + other.used) * 2)
	}
	// Empty target and same-sized clean source: copy slots directly.
	if s.fill == 0 && s.mask == other.mask && other.fill == other.used {
		for i := range other.table {
			if other.table[i].state == pySetActive {
				s.table[i] = other.table[i]
			}
		}
		s.fill = other.fill
		s.used = other.used
		return
	}
	// Empty target: clean insertion in table order.
	if s.fill == 0 {
		s.fill = other.used
		s.used = other.used
		for i := range other.table {
			if other.table[i].state == pySetActive {
				s.insertClean(s.table, s.mask, other.table[i].key, other.table[i].hash)
			}
		}
		return
	}
	for i := range other.table {
		if other.table[i].state == pySetActive {
			s.addEntry(other.table[i].key, other.table[i].hash)
		}
	}
}

// InPlaceOr is PyNumber_InPlaceOr for two sets.
func (s *pySet) InPlaceOr(other *pySet) {
	if other != nil && other != s {
		s.merge(other)
	}
}
