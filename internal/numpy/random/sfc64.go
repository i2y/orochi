// Translation of numpy/random/src/sfc64/sfc64.c, sfc64.h, and the arithmetic
// of numpy/random/_sfc64.pyx in NumPy 2.5.5.
//
// Adapted from a C++ implementation of Chris Doty-Humphrey's SFC PRNG.
// Copyright (c) 2018 Melissa E. O'Neill; copyright (c) 2005-2025 NumPy
// Developers. Distributed under the MIT license in section 3.8
// of THIRD_PARTY_NOTICES.md.

package random

import "math/bits"

// SFC64 translates sfc64_state and the bit generator in _sfc64.pyx.
type SFC64 struct {
	s         [4]uint64
	hasUint32 int
	uinteger  uint32
}

// SFC64State is the state represented by the state dict in _sfc64.pyx.
type SFC64State struct {
	State     [4]uint64
	HasUint32 int
	Uinteger  uint32
}

// NewSFC64 translates SFC64.__init__ for caller-supplied entropy.
func NewSFC64(seed any) (*SFC64, error) {
	ss, err := asSeedSequence(seed)
	if err != nil {
		return nil, err
	}
	val, err := ss.GenerateState64(3)
	if err != nil {
		return nil, err
	}
	s := &SFC64{}
	s.SetSeed([3]uint64{val[0], val[1], val[2]})
	s.resetStateVariables()
	return s, nil
}

func rotl64(value uint64, rot uint) uint64 {
	return bits.RotateLeft64(value, int(rot))
}

func sfc64Next(s *[4]uint64) uint64 {
	tmp := s[0] + s[1] + s[3]
	s[3]++

	s[0] = s[1] ^ (s[1] >> 11)
	s[1] = s[2] + (s[2] << 3)
	s[2] = rotl64(s[2], 24) + tmp

	return tmp
}

// SetSeed translates sfc64_set_seed.
func (s *SFC64) SetSeed(seed [3]uint64) {
	// Conservatively stick with the original formula.
	s.s[0] = seed[0]
	s.s[1] = seed[1]
	s.s[2] = seed[2]
	s.s[3] = 1

	for i := 0; i < 12; i++ {
		_ = sfc64Next(&s.s)
	}
}

func (s *SFC64) resetStateVariables() {
	s.hasUint32 = 0
	s.uinteger = 0
}

// NextUint64 translates sfc64_next64.
func (s *SFC64) NextUint64() uint64 { return sfc64Next(&s.s) }

// NextUint32 translates sfc64_next32, including its buffered upper half.
func (s *SFC64) NextUint32() uint32 {
	if s.hasUint32 != 0 {
		s.hasUint32 = 0
		return s.uinteger
	}
	next := sfc64Next(&s.s)
	s.hasUint32 = 1
	s.uinteger = uint32(next >> 32)
	return uint32(next & 0xffffffff)
}

// NextDouble translates sfc64_double in _sfc64.pyx.
func (s *SFC64) NextDouble() float64 { return uint64ToDouble(s.NextUint64()) }

// NextRaw translates the next_raw assignment in SFC64.__init__.
func (s *SFC64) NextRaw() uint64 { return s.NextUint64() }

// State translates sfc64_get_state and the state property in _sfc64.pyx.
func (s *SFC64) State() SFC64State {
	return SFC64State{State: s.s, HasUint32: s.hasUint32, Uinteger: s.uinteger}
}

// SetState translates sfc64_set_state and the state setter in _sfc64.pyx.
func (s *SFC64) SetState(state SFC64State) {
	s.s = state.State
	s.hasUint32 = state.HasUint32
	s.uinteger = state.Uinteger
}

var _ BitGen = (*SFC64)(nil)
