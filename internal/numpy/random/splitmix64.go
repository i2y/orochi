// Translation of numpy/random/src/splitmix64/splitmix64.c and splitmix64.h in
// NumPy 2.5.5.
//
// Written in 2015 by Sebastiano Vigna and dedicated to the public domain
// (CC0); modifications by Kevin Sheppard and NumPy are under the licenses in
// LICENSE.txt and LICENSE.md.

package random

// SplitMix64 translates splitmix64_state.
type SplitMix64 struct {
	state     uint64
	hasUint32 int
	uinteger  uint32
}

// NewSplitMix64 constructs the state with the supplied initial uint64 state.
// NumPy does not expose this generator through a modern bit-generator class;
// it is included because it is part of NumPy's random C sources.
func NewSplitMix64(seed uint64) *SplitMix64 {
	return &SplitMix64{state: seed}
}

func splitmix64Next(state *uint64) uint64 {
	*state += 0x9e3779b97f4a7c15
	z := *state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// NextUint64 translates splitmix64_next64.
func (s *SplitMix64) NextUint64() uint64 { return splitmix64Next(&s.state) }

// NextUint32 translates splitmix64_next32, including its buffered upper half.
func (s *SplitMix64) NextUint32() uint32 {
	if s.hasUint32 != 0 {
		s.hasUint32 = 0
		return s.uinteger
	}
	next := s.NextUint64()
	s.hasUint32 = 1
	s.uinteger = uint32(next >> 32)
	return uint32(next & 0xffffffff)
}

// NextDouble follows the uint64-to-double conversion used by the 64-bit
// NumPy bit generators. splitmix64 itself has no NumPy class supplying this
// function.
func (s *SplitMix64) NextDouble() float64 { return uint64ToDouble(s.NextUint64()) }

// NextRaw returns the raw 64-bit stream.
func (s *SplitMix64) NextRaw() uint64 { return s.NextUint64() }

// State returns the complete mutable state by value.
func (s *SplitMix64) State() (state uint64, hasUint32 int, uinteger uint32) {
	return s.state, s.hasUint32, s.uinteger
}

// SetState sets the complete mutable state.
func (s *SplitMix64) SetState(state uint64, hasUint32 int, uinteger uint32) {
	s.state = state
	s.hasUint32 = hasUint32
	s.uinteger = uinteger
}

var _ BitGen = (*SplitMix64)(nil)
