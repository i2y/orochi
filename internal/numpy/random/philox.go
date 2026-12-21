// Translation of numpy/random/src/philox/philox.c, philox.h, and the
// arithmetic of numpy/random/_philox.pyx in NumPy 2.5.5.
//
// Copyright 2010-2012 D. E. Shaw Research; copyright (c) 2005-2025 NumPy
// Developers. Distributed under the licenses in LICENSE.txt and LICENSE.md
// and D. E. Shaw Research's in section 3.8 of THIRD_PARTY_NOTICES.md.

package random

import (
	"errors"
	"math/bits"
)

const philoxBufferSize = 4

type philox4x64Ctr [4]uint64
type philox4x64Key [2]uint64

func philoxBumpKey(key philox4x64Key) philox4x64Key {
	key[0] += 0x9E3779B97F4A7C15
	key[1] += 0xBB67AE8584CAA73B
	return key
}

func philoxRound(ctr philox4x64Ctr, key philox4x64Key) philox4x64Ctr {
	hi0, lo0 := bits.Mul64(0xD2E7470EE14C6C93, ctr[0])
	hi1, lo1 := bits.Mul64(0xCA5A826395121157, ctr[2])
	return philox4x64Ctr{hi1 ^ ctr[1] ^ key[0], lo1, hi0 ^ ctr[3] ^ key[1], lo0}
}

func philox4x64R(rounds uint, ctr philox4x64Ctr, key philox4x64Key) philox4x64Ctr {
	if rounds > 0 {
		ctr = philoxRound(ctr, key)
	}
	if rounds > 1 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 2 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 3 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 4 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 5 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 6 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 7 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 8 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 9 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 10 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 11 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 12 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 13 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 14 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	if rounds > 15 {
		key = philoxBumpKey(key)
		ctr = philoxRound(ctr, key)
	}
	return ctr
}

// Philox translates philox_state and the bit generator in _philox.pyx.
type Philox struct {
	ctr       philox4x64Ctr
	key       philox4x64Key
	bufferPos int
	buffer    [philoxBufferSize]uint64
	hasUint32 int
	uinteger  uint32
}

// PhiloxState is the state represented by the state dict in _philox.pyx.
type PhiloxState struct {
	Counter   [4]uint64
	Key       [2]uint64
	Buffer    [philoxBufferSize]uint64
	BufferPos int
	HasUint32 int
	Uinteger  uint32
}

// NewPhilox translates Philox.__init__ when seed rather than key is used.
func NewPhilox(seed any) (*Philox, error) {
	ss, err := asSeedSequence(seed)
	if err != nil {
		return nil, err
	}
	key, err := ss.GenerateState64(2)
	if err != nil {
		return nil, err
	}
	return NewPhiloxWithKeyCounter([2]uint64{key[0], key[1]}, [4]uint64{}), nil
}

// NewPhiloxWithKeyCounter translates the direct key/counter form of
// Philox.__init__. The arrays use NumPy's little-endian uint64 representation.
func NewPhiloxWithKeyCounter(key [2]uint64, counter [4]uint64) *Philox {
	p := &Philox{}
	p.key = key
	p.ctr = counter
	p.resetStateVariables()
	return p
}

func (p *Philox) resetStateVariables() {
	p.hasUint32 = 0
	p.uinteger = 0
	p.bufferPos = philoxBufferSize
	for i := range p.buffer {
		p.buffer[i] = 0
	}
}

func (p *Philox) next() uint64 {
	if p.bufferPos < philoxBufferSize {
		out := p.buffer[p.bufferPos]
		p.bufferPos++
		return out
	}
	// Generate 4 new uint64 values.
	p.ctr[0]++
	// Handle carry.
	if p.ctr[0] == 0 {
		p.ctr[1]++
		if p.ctr[1] == 0 {
			p.ctr[2]++
			if p.ctr[2] == 0 {
				p.ctr[3]++
			}
		}
	}
	ct := philox4x64R(10, p.ctr, p.key)
	for i := 0; i < 4; i++ {
		p.buffer[i] = ct[i]
	}
	p.bufferPos = 1
	return p.buffer[0]
}

// NextUint64 translates philox_next64/philox_next.
func (p *Philox) NextUint64() uint64 { return p.next() }

// NextUint32 translates philox_next32, including its buffered upper half.
func (p *Philox) NextUint32() uint32 {
	if p.hasUint32 != 0 {
		p.hasUint32 = 0
		return p.uinteger
	}
	next := p.next()
	p.hasUint32 = 1
	p.uinteger = uint32(next >> 32)
	return uint32(next & 0xffffffff)
}

// NextDouble translates philox_double in _philox.pyx.
func (p *Philox) NextDouble() float64 { return uint64ToDouble(p.NextUint64()) }

// NextRaw translates the next_raw assignment in Philox.__init__.
func (p *Philox) NextRaw() uint64 { return p.NextUint64() }

// State translates the state property getter in _philox.pyx.
func (p *Philox) State() PhiloxState {
	return PhiloxState{
		Counter:   p.ctr,
		Key:       p.key,
		Buffer:    p.buffer,
		BufferPos: p.bufferPos,
		HasUint32: p.hasUint32,
		Uinteger:  p.uinteger,
	}
}

// SetState translates the state property setter in _philox.pyx.
func (p *Philox) SetState(state PhiloxState) error {
	if state.BufferPos < 1 || state.BufferPos > philoxBufferSize {
		return errors.New("buffer_pos must be between 1 and 4")
	}
	p.ctr = state.Counter
	p.key = state.Key
	p.buffer = state.Buffer
	p.bufferPos = state.BufferPos
	p.hasUint32 = state.HasUint32
	p.uinteger = state.Uinteger
	return nil
}

func philoxAdvanceRaw(step [4]uint64, state *Philox) {
	carry := uint64(0)
	for i := 0; i < 4; i++ {
		if carry == 1 {
			state.ctr[i]++
			if state.ctr[i] == 0 {
				carry = 1
			} else {
				carry = 0
			}
		}
		vOrig := state.ctr[i]
		state.ctr[i] += step[i]
		if state.ctr[i] < vOrig && carry == 0 {
			carry = 1
		}
	}
}

// Advance translates philox_advance plus the state-variable reset in
// Philox.advance. The step array uses NumPy's little-endian uint64 form.
func (p *Philox) Advance(step [4]uint64) {
	philoxAdvanceRaw(step, p)
	p.resetStateVariables()
}

// Jumped translates Philox.jumped. The step is jumps*2**128 modulo 2**256;
// as in Python, negative counts are first reduced modulo 2**256.
func (p *Philox) Jumped(jumps int) *Philox {
	out := &Philox{}
	*out = *p
	var step [4]uint64
	// Multiplication by 2**128 shifts the low 128 bits of jumps into words
	// 2 and 3. The sign extension is the high half of a negative count's
	// residue modulo 2**128.
	step[2] = uint64(jumps)
	if jumps < 0 {
		step[3] = ^uint64(0)
	}
	out.Advance(step)
	return out
}

var _ BitGen = (*Philox)(nil)
