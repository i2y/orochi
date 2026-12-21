// Translation of numpy/random/src/mt19937/mt19937.c, mt19937.h,
// mt19937-jump.c, mt19937-jump.h, and the seeding arithmetic of
// numpy/random/_mt19937.pyx in NumPy 2.5.5.
//
// Copyright (c) 2003-2005 Jean-Sebastien Roy; copyright (C) 1997-2002
// Makoto Matsumoto and Takuji Nishimura; copyright (c) 2005-2025 NumPy
// Developers. Distributed under the licenses in LICENSE.txt and LICENSE.md
// and those of MT19937 in section 3.8 of THIRD_PARTY_NOTICES.md.

package random

import (
	"errors"
	"fmt"
	"math"
	"reflect"
)

const (
	rkStateLen = 624
	mt19937N   = 624
	mt19937M   = 397
	matrixA    = uint32(0x9908b0df)
	upperMask  = uint32(0x80000000)
	lowerMask  = uint32(0x7fffffff)
)

// MT19937 translates mt19937_state and its associated functions.
type MT19937 struct {
	key [rkStateLen]uint32
	pos int
}

// MT19937State is the externally visible state represented by the state dict
// in _mt19937.pyx: key and pos.
type MT19937State struct {
	Key [rkStateLen]uint32
	Pos int
}

// NewMT19937 translates MT19937.__init__ for caller-supplied entropy. seed may
// be a *SeedSequence or any entropy value accepted by NewSeedSequence.
func NewMT19937(seed any) (*MT19937, error) {
	ss, err := asSeedSequence(seed)
	if err != nil {
		return nil, err
	}
	val, err := ss.GenerateState32(rkStateLen)
	if err != nil {
		return nil, err
	}
	m := &MT19937{}
	// MSB is 1; assuring non-zero initial array.
	m.key[0] = 0x80000000
	for i := 1; i < rkStateLen; i++ {
		m.key[i] = val[i]
	}
	m.pos = rkStateLen - 1 // Cython leaves i at 623 after range(1, 624).
	return m, nil
}

func asSeedSequence(seed any) (*SeedSequence, error) {
	if ss, ok := seed.(*SeedSequence); ok {
		if ss == nil {
			return nil, errors.New("nil SeedSequence")
		}
		return ss, nil
	}
	return NewSeedSequence(seed, nil, defaultPoolSize, 0)
}

// Seed translates mt19937_seed. This is the scalar path used by legacy
// seeding, not the SeedSequence path used by NewMT19937.
func (m *MT19937) Seed(seed uint32) {
	var pos int
	seed &= 0xffffffff

	// Knuth's PRNG as used in the Mersenne Twister reference implementation.
	for pos = 0; pos < rkStateLen; pos++ {
		m.key[pos] = seed
		seed = 1812433253*(seed^(seed>>30)) + uint32(pos) + 1
	}
	m.pos = rkStateLen
}

// initGenrand translates the static init_genrand function in mt19937.c.
func (m *MT19937) initGenrand(s uint32) {
	m.key[0] = s & 0xffffffff
	mti := 1
	for ; mti < rkStateLen; mti++ {
		m.key[mti] = 1812433253*(m.key[mti-1]^(m.key[mti-1]>>30)) + uint32(mti)
		m.key[mti] &= 0xffffffff
	}
	m.pos = mti
}

// InitByArray translates mt19937_init_by_array. This is the array path used by
// legacy seeding, not the SeedSequence path used by NewMT19937.
func (m *MT19937) InitByArray(initKey []uint32) {
	i := 1
	j := 0
	keyLength := len(initKey)

	m.initGenrand(19650218)
	k := rkStateLen
	if keyLength > rkStateLen {
		k = keyLength
	}
	for ; k > 0; k-- {
		// non linear
		m.key[i] = (m.key[i] ^ ((m.key[i-1] ^ (m.key[i-1] >> 30)) * 1664525)) +
			initKey[j] + uint32(j)
		m.key[i] &= 0xffffffff
		i++
		j++
		if i >= rkStateLen {
			m.key[0] = m.key[rkStateLen-1]
			i = 1
		}
		if j >= keyLength {
			j = 0
		}
	}
	for k = rkStateLen - 1; k > 0; k-- {
		m.key[i] = (m.key[i] ^ ((m.key[i-1] ^ (m.key[i-1] >> 30)) * 1566083941)) -
			uint32(i) // non linear
		m.key[i] &= 0xffffffff
		i++
		if i >= rkStateLen {
			m.key[0] = m.key[rkStateLen-1]
			i = 1
		}
	}

	m.key[0] = 0x80000000 // MSB is 1; assuring non-zero initial array
}

// LegacySeed translates the arithmetic of MT19937._legacy_seeding for an
// integer seed or a one-dimensional sequence of integer seeds. It does not
// accept nil because OS entropy is outside this package's scope.
func (m *MT19937) LegacySeed(seed any) error {
	if seed == nil {
		return errors.New("seed must be supplied; OS entropy is outside this package's scope")
	}
	if v, ok := integerValue(seed); ok {
		if v.Sign() < 0 || v.BitLen() > 32 {
			return errors.New("seed must be between 0 and 2**32 - 1")
		}
		m.Seed(uint32(v.Uint64()))
		return nil
	}

	v := reflect.ValueOf(seed)
	if v.IsValid() && (v.Kind() == reflect.Slice || v.Kind() == reflect.Array) {
		if v.Len() == 0 {
			return errors.New("seed must be non-empty")
		}
		key := make([]uint32, v.Len())
		for i := 0; i < v.Len(); i++ {
			elem := v.Index(i)
			if elem.Kind() == reflect.Interface {
				elem = elem.Elem()
			}
			iv, ok := integerReflectValue(elem)
			if !ok || iv.Sign() < 0 || iv.BitLen() > 32 {
				return errors.New("seed must be between 0 and 2**32 - 1")
			}
			key[i] = uint32(iv.Uint64())
		}
		m.InitByArray(key)
		return nil
	}
	return fmt.Errorf("seed must be an integer or a sequence of integers, not %T", seed)
}

// NextUint32 translates mt19937_next32/mt19937_next.
func (m *MT19937) NextUint32() uint32 {
	if m.pos == rkStateLen {
		// Move to function to help inlining in the C implementation.
		m.Gen()
	}
	y := m.key[m.pos]
	m.pos++

	// Tempering.
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18

	return y
}

// Gen translates mt19937_gen.
func (m *MT19937) Gen() {
	var y uint32
	i := 0

	for ; i < mt19937N-mt19937M; i++ {
		y = (m.key[i] & upperMask) | (m.key[i+1] & lowerMask)
		m.key[i] = m.key[i+mt19937M] ^ (y >> 1) ^ ((uint32(0) - (y & 1)) & matrixA)
	}
	for ; i < mt19937N-1; i++ {
		y = (m.key[i] & upperMask) | (m.key[i+1] & lowerMask)
		m.key[i] = m.key[i+(mt19937M-mt19937N)] ^ (y >> 1) ^ ((uint32(0) - (y & 1)) & matrixA)
	}
	y = (m.key[mt19937N-1] & upperMask) | (m.key[0] & lowerMask)
	m.key[mt19937N-1] = m.key[mt19937M-1] ^ (y >> 1) ^ ((uint32(0) - (y & 1)) & matrixA)

	m.pos = 0
}

// NextUint64 translates mt19937_next64.
func (m *MT19937) NextUint64() uint64 {
	return uint64(m.NextUint32())<<32 | uint64(m.NextUint32())
}

// NextDouble translates mt19937_next_double.
func (m *MT19937) NextDouble() float64 {
	a := int32(m.NextUint32() >> 5)
	b := int32(m.NextUint32() >> 6)
	return math.FMA(float64(a), 67108864.0, float64(b)) / 9007199254740992.0
}

// NextRaw translates mt19937_raw in _mt19937.pyx.
func (m *MT19937) NextRaw() uint64 {
	return uint64(m.NextUint32())
}

// State translates the state property getter in _mt19937.pyx.
func (m *MT19937) State() MT19937State {
	return MT19937State{Key: m.key, Pos: m.pos}
}

// SetState translates the state property setter in _mt19937.pyx.
func (m *MT19937) SetState(state MT19937State) error {
	if state.Pos < 0 || state.Pos > rkStateLen {
		return errors.New("state position must be between 0 and 624")
	}
	m.key = state.Key
	m.pos = state.Pos
	return nil
}

func copyMT19937State(target, state *MT19937) {
	target.key = state.key
	target.pos = state.pos
}

// genNext translates gen_next in mt19937-jump.c.
func genNext(state *MT19937) {
	var num int
	var y uint32
	mag02 := [2]uint32{0, matrixA}

	num = state.pos
	if num < mt19937N-mt19937M {
		y = (state.key[num] & upperMask) | (state.key[num+1] & lowerMask)
		state.key[num] = state.key[num+mt19937M] ^ (y >> 1) ^ mag02[y%2]
		state.pos++
	} else if num < mt19937N-1 {
		y = (state.key[num] & upperMask) | (state.key[num+1] & lowerMask)
		state.key[num] = state.key[num+(mt19937M-mt19937N)] ^ (y >> 1) ^ mag02[y%2]
		state.pos++
	} else if num == mt19937N-1 {
		y = (state.key[mt19937N-1] & upperMask) | (state.key[0] & lowerMask)
		state.key[mt19937N-1] = state.key[mt19937M-1] ^ (y >> 1) ^ mag02[y%2]
		state.pos = 0
	}
}

func addState(state1, state2 *MT19937) {
	pt1, pt2 := state1.pos, state2.pos
	var i int
	if pt2-pt1 >= 0 {
		for i = 0; i < mt19937N-pt2; i++ {
			state1.key[i+pt1] ^= state2.key[i+pt2]
		}
		for ; i < mt19937N-pt1; i++ {
			state1.key[i+pt1] ^= state2.key[i+(pt2-mt19937N)]
		}
		for ; i < mt19937N; i++ {
			state1.key[i+(pt1-mt19937N)] ^= state2.key[i+(pt2-mt19937N)]
		}
	} else {
		for i = 0; i < mt19937N-pt1; i++ {
			state1.key[i+pt1] ^= state2.key[i+pt2]
		}
		for ; i < mt19937N-pt2; i++ {
			state1.key[i+(pt1-mt19937N)] ^= state2.key[i+pt2]
		}
		for ; i < mt19937N; i++ {
			state1.key[i+(pt1-mt19937N)] ^= state2.key[i+(pt2-mt19937N)]
		}
	}
}

func getCoef(pf []uint32, deg uint) uint32 {
	if pf[deg>>5]&(1<<(deg&0x1f)) != 0 {
		return 1
	}
	return 0
}

// horner1 translates horner1 in mt19937-jump.c.
func horner1(pf []uint32, state *MT19937) {
	i := 19937 - 1
	temp := &MT19937{}

	for getCoef(pf, uint(i)) == 0 {
		i--
	}

	if i > 0 {
		copyMT19937State(temp, state)
		genNext(temp)
		i--
		for ; i > 0; i-- {
			if getCoef(pf, uint(i)) != 0 {
				addState(temp, state)
			}
			genNext(temp)
		}
		if getCoef(pf, 0) != 0 {
			addState(temp, state)
		}
	} else if i == 0 {
		copyMT19937State(temp, state)
	}

	copyMT19937State(state, temp)
}

// Jump translates mt19937_jump/mt19937_jump_state. It advances the state as
// if 2**128 draws had been made.
func (m *MT19937) Jump() {
	pf := make([]uint32, len(mt19937PolyCoef))
	copy(pf, mt19937PolyCoef[:])

	if m.pos >= mt19937N {
		m.pos = 0
	}

	horner1(pf, m)
}

// Jumped translates MT19937.jumped in _mt19937.pyx.
func (m *MT19937) Jumped(jumps int) *MT19937 {
	out := &MT19937{}
	copyMT19937State(out, m)
	for i := 0; i < jumps; i++ {
		out.Jump()
	}
	return out
}
