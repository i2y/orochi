// Translation of numpy/random/src/pcg64/pcg64.c, pcg64.h, and the arithmetic
// of numpy/random/_pcg64.pyx in NumPy 2.5.5.
//
// PCG Random Number Generation for C. Copyright 2014 Melissa O'Neill
// <oneill@pcg-random.org>; copyright 2015 Robert Kern; copyright (c)
// 2005-2025 NumPy Developers. Distributed under the MIT license carried by
// pcg64.h (in section 3.8 of THIRD_PARTY_NOTICES.md) and the licenses in
// LICENSE.txt and LICENSE.md.

package random

import "math/bits"

// Uint128 is a 128-bit unsigned integer stored as high and low 64-bit words,
// matching the external state layout used by pcg64_get_state.
type Uint128 struct {
	High uint64
	Low  uint64
}

const (
	pcgDefaultMultiplierHigh = uint64(2549297995355413924)
	pcgDefaultMultiplierLow  = uint64(4865540595714422341)
	pcgCheapMultiplier128    = uint64(0xda942042e4dd58b5)
)

func pcgDefaultMultiplier128() Uint128 {
	return Uint128{High: pcgDefaultMultiplierHigh, Low: pcgDefaultMultiplierLow}
}

func pcgCheapMultiplier() Uint128 {
	return Uint128{High: 0, Low: pcgCheapMultiplier128}
}

func pcg128Add(a, b Uint128) Uint128 {
	low, carry := bits.Add64(a.Low, b.Low, 0)
	high, _ := bits.Add64(a.High, b.High, carry)
	return Uint128{High: high, Low: low}
}

func pcg128Mult(a, b Uint128) Uint128 {
	h1 := a.High*b.Low + a.Low*b.High
	hi, lo := bits.Mul64(a.Low, b.Low)
	hi += h1
	return Uint128{High: hi, Low: lo}
}

func pcg128Mult64(a Uint128, b uint64) Uint128 {
	h1 := a.High * b
	hi, lo := bits.Mul64(a.Low, b)
	hi += h1
	return Uint128{High: hi, Low: lo}
}

func pcg128ShiftLeft1(a Uint128) Uint128 {
	return Uint128{High: (a.High << 1) | (a.Low >> 63), Low: a.Low << 1}
}

func pcgRotateRight64(value uint64, rot uint) uint64 {
	return bits.RotateLeft64(value, -int(rot))
}

type pcg64Core struct {
	state     Uint128
	inc       Uint128
	hasUint32 int
	uinteger  uint32
}

func (p *pcg64Core) setseqStep() {
	p.state = pcg128Add(pcg128Mult(p.state, pcgDefaultMultiplier128()), p.inc)
}

func pcgOutputXSLRR12864(state Uint128) uint64 {
	return pcgRotateRight64(state.High^state.Low, uint(state.High>>58))
}

func (p *pcg64Core) setseqSeed(initstate, initseq Uint128) {
	p.state = Uint128{}
	p.inc = pcg128ShiftLeft1(initseq)
	p.inc.Low |= 1
	p.setseqStep()
	p.state = pcg128Add(p.state, initstate)
	p.setseqStep()
}

func (p *pcg64Core) setseqRandom() uint64 {
	p.setseqStep()
	return pcgOutputXSLRR12864(p.state)
}

func (p *pcg64Core) cmStep() {
	p.state = pcg128Add(pcg128Mult64(p.state, pcgCheapMultiplier128), p.inc)
}

func pcgOutputCM12864(state Uint128) uint64 {
	hi := state.High
	lo := state.Low

	lo |= 1
	hi ^= hi >> 32
	hi *= 0xda942042e4dd58b5
	hi ^= hi >> 48
	hi *= lo
	return hi
}

func (p *pcg64Core) cmRandom() uint64 {
	ret := pcgOutputCM12864(p.state)
	p.cmStep()
	return ret
}

func pcgAdvanceLCG128(state, delta, curMult, curPlus Uint128) Uint128 {
	accMult := Uint128{High: 0, Low: 1}
	accPlus := Uint128{}
	for delta.High > 0 || delta.Low > 0 {
		if delta.Low&1 != 0 {
			accMult = pcg128Mult(accMult, curMult)
			accPlus = pcg128Add(pcg128Mult(accPlus, curMult), curPlus)
		}
		curPlus = pcg128Mult(pcg128Add(curMult, Uint128{Low: 1}), curPlus)
		curMult = pcg128Mult(curMult, curMult)
		delta.Low = (delta.Low >> 1) | (delta.High << 63)
		delta.High >>= 1
	}
	return pcg128Add(pcg128Mult(accMult, state), accPlus)
}

func (p *pcg64Core) seed(seed, inc [2]uint64) {
	s := Uint128{High: seed[0], Low: seed[1]}
	i := Uint128{High: inc[0], Low: inc[1]}
	// NumPy uses pcg64_set_seed for both PCG64 and PCG64DXSM; that function
	// invokes the XSL-RR seeding routine even when the DXSM output is later
	// selected.
	p.setseqSeed(s, i)
}

func (p *pcg64Core) getState() PCG64State {
	return PCG64State{
		State:     p.state,
		Inc:       p.inc,
		HasUint32: p.hasUint32,
		Uinteger:  p.uinteger,
	}
}

func (p *pcg64Core) setState(state PCG64State) {
	p.state = state.State
	p.inc = state.Inc
	p.hasUint32 = state.HasUint32
	p.uinteger = state.Uinteger
}

func (p *pcg64Core) resetStateVariables() {
	p.hasUint32 = 0
	p.uinteger = 0
}

// PCG64State is the state represented by the state dict in _pcg64.pyx.
type PCG64State struct {
	State     Uint128
	Inc       Uint128
	HasUint32 int
	Uinteger  uint32
}

// PCG64 translates the PCG XSL RR 128/64 bit generator.
type PCG64 struct {
	core pcg64Core
}

// NewPCG64 translates PCG64.__init__ for caller-supplied entropy. seed may be
// a *SeedSequence or any entropy value accepted by NewSeedSequence.
func NewPCG64(seed any) (*PCG64, error) {
	ss, err := asSeedSequence(seed)
	if err != nil {
		return nil, err
	}
	val, err := ss.GenerateState64(4)
	if err != nil {
		return nil, err
	}
	p := &PCG64{}
	p.core.seed([2]uint64{val[0], val[1]}, [2]uint64{val[2], val[3]})
	p.core.resetStateVariables()
	return p, nil
}

// NextUint64 translates pcg64_next64/pcg_setseq_128_xsl_rr_64_random_r.
func (p *PCG64) NextUint64() uint64 { return p.core.setseqRandom() }

// NextUint32 translates pcg64_next32, including its buffered upper half.
func (p *PCG64) NextUint32() uint32 {
	if p.core.hasUint32 != 0 {
		p.core.hasUint32 = 0
		return p.core.uinteger
	}
	next := p.NextUint64()
	p.core.hasUint32 = 1
	p.core.uinteger = uint32(next >> 32)
	return uint32(next & 0xffffffff)
}

// NextDouble translates pcg64_double in _pcg64.pyx.
func (p *PCG64) NextDouble() float64 { return uint64ToDouble(p.NextUint64()) }

// NextRaw translates the next_raw assignment in PCG64.__init__.
func (p *PCG64) NextRaw() uint64 { return p.NextUint64() }

// State translates the state property getter in _pcg64.pyx.
func (p *PCG64) State() PCG64State { return p.core.getState() }

// SetState translates the state property setter in _pcg64.pyx.
func (p *PCG64) SetState(state PCG64State) { p.core.setState(state) }

// Advance translates pcg64_advance plus the state-variable reset in
// PCG64.advance.
func (p *PCG64) Advance(delta Uint128) {
	p.core.state = pcgAdvanceLCG128(p.core.state, delta, pcgDefaultMultiplier128(), p.core.inc)
	p.core.resetStateVariables()
}

// Jumped translates PCG64.jumped. Negative jump counts follow the same modular
// multiplication as arbitrary-precision Python integers reduced modulo 2**128.
func (p *PCG64) Jumped(jumps int) *PCG64 {
	out := &PCG64{}
	out.core = p.core
	step := pcgJumpStep(jumps)
	out.Advance(step)
	return out
}

func pcgJumpStep(jumps int) Uint128 {
	// step = 0x9e3779b97f4a7c15f39cc0605cedc835, multiplied by jumps and
	// reduced modulo 2**128.
	base := Uint128{High: 0x9e3779b97f4a7c15, Low: 0xf39cc0605cedc835}
	return mulUint128ByInt64(base, int64(jumps))
}

func mulUint128ByInt64(a Uint128, n int64) Uint128 {
	// Reduce the signed count modulo 2**128 before multiplying. The low word
	// is Go's int64-to-uint64 conversion, and the high word sign-extends it.
	high := uint64(0)
	if n < 0 {
		high = ^uint64(0)
	}
	return pcg128Mult(a, Uint128{High: high, Low: uint64(n)})
}

// PCG64DXSM translates the PCG CM DXSM 128/64 bit generator.
type PCG64DXSM struct {
	core pcg64Core
}

// NewPCG64DXSM translates PCG64DXSM.__init__ for caller-supplied entropy.
func NewPCG64DXSM(seed any) (*PCG64DXSM, error) {
	ss, err := asSeedSequence(seed)
	if err != nil {
		return nil, err
	}
	val, err := ss.GenerateState64(4)
	if err != nil {
		return nil, err
	}
	p := &PCG64DXSM{}
	p.core.seed([2]uint64{val[0], val[1]}, [2]uint64{val[2], val[3]})
	p.core.resetStateVariables()
	return p, nil
}

// NextUint64 translates pcg64_cm_next64/pcg_cm_random_r.
func (p *PCG64DXSM) NextUint64() uint64 { return p.core.cmRandom() }

// NextUint32 translates pcg64_cm_next32, including its buffered upper half.
func (p *PCG64DXSM) NextUint32() uint32 {
	if p.core.hasUint32 != 0 {
		p.core.hasUint32 = 0
		return p.core.uinteger
	}
	next := p.NextUint64()
	p.core.hasUint32 = 1
	p.core.uinteger = uint32(next >> 32)
	return uint32(next & 0xffffffff)
}

// NextDouble translates pcg64_cm_double in _pcg64.pyx.
func (p *PCG64DXSM) NextDouble() float64 { return uint64ToDouble(p.NextUint64()) }

// NextRaw translates the next_raw assignment in PCG64DXSM.__init__.
func (p *PCG64DXSM) NextRaw() uint64 { return p.NextUint64() }

// State translates the state property getter in _pcg64.pyx.
func (p *PCG64DXSM) State() PCG64State { return p.core.getState() }

// SetState translates the state property setter in _pcg64.pyx.
func (p *PCG64DXSM) SetState(state PCG64State) { p.core.setState(state) }

// Advance translates pcg64_cm_advance plus the state-variable reset in
// PCG64DXSM.advance.
func (p *PCG64DXSM) Advance(delta Uint128) {
	p.core.state = pcgAdvanceLCG128(p.core.state, delta, pcgCheapMultiplier(), p.core.inc)
	p.core.resetStateVariables()
}

// Jumped translates PCG64DXSM.jumped.
func (p *PCG64DXSM) Jumped(jumps int) *PCG64DXSM {
	out := &PCG64DXSM{}
	out.core = p.core
	out.Advance(pcgJumpStep(jumps))
	return out
}

var _ BitGen = (*PCG64)(nil)
var _ BitGen = (*PCG64DXSM)(nil)
