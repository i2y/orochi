package random

import (
	"crypto/sha256"
	"encoding/binary"
	"math/big"
	"testing"
)

func mt19937KeySHA256(key [624]uint32) string {
	var buf [4]byte
	h := sha256.New()
	for _, v := range key {
		binary.LittleEndian.PutUint32(buf[:], v)
		h.Write(buf[:])
	}
	return string(hexEncode(h.Sum(nil)))
}

func hexEncode(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[2*i] = digits[v>>4]
		out[2*i+1] = digits[v&15]
	}
	return string(out)
}

func TestMT19937Jumped(t *testing.T) {
	configs := []struct {
		seed        any
		steps       int
		initialHash string
		initialPos  int
		jumpedHash  string
		jumpedPos   int
	}{
		{uint64(0), 10, "bb1636883c2707b51c5b7fc26c6927af4430f2e0785a8c7bc886337f919f9edf", 9, "ff682ac12bb140f2d72fba8d3506cf4e46817a0db27aae1683867629031d8d55", 598},
		{uint64(384908324), 312, "16b791a1e04886ccbbb4d448d6ff791267dc458ae599475d08d5cced29d11614", 311, "a0110a2cf23b56be0feaed8f787a7fc84bef0cb5623003d75b26bdfa1c18002c", 276},
		{[]uint64{839438204, 980239840, 859048019, 821}, 511, "d306cf01314d51bd37892d874308200951a35265ede54d200f1e065004c3e9ea", 510, "0e00ab449f01a5195a83b4aee0dfbc2ce8d46466a640b92e33977d2e42f777f8", 475},
	}
	for i, config := range configs {
		mt, err := NewMT19937(config.seed)
		if err != nil {
			t.Fatalf("config %d constructor: %v", i, err)
		}
		for j := 0; j < config.steps; j++ {
			mt.NextRaw()
		}
		state := mt.State()
		if state.Pos != config.initialPos {
			t.Errorf("config %d initial pos: got %d, want %d", i, state.Pos, config.initialPos)
		}
		if got := mt19937KeySHA256(state.Key); got != config.initialHash {
			t.Errorf("config %d initial sha256: got %s, want %s", i, got, config.initialHash)
		}
		jumped := mt.Jumped(1)
		jstate := jumped.State()
		if jstate.Pos != config.jumpedPos {
			t.Errorf("config %d jumped pos: got %d, want %d", i, jstate.Pos, config.jumpedPos)
		}
		if got := mt19937KeySHA256(jstate.Key); got != config.jumpedHash {
			t.Errorf("config %d jumped sha256: got %s, want %s", i, got, config.jumpedHash)
		}
	}
}

func TestPCG64AdvanceLarge(t *testing.T) {
	pcg, err := NewPCG64(uint64(38219308213743))
	if err != nil {
		t.Fatal(err)
	}
	initial := uint128FromDecimal("287608843259529770491897792873167516365")
	if got := pcg.State().State; got != initial {
		t.Fatalf("initial state: got %+v, want %+v", got, initial)
	}
	var delta Uint128
	for _, bit := range []uint{96, 64, 32, 16, 8, 4, 2, 1} {
		if bit >= 64 {
			delta.High += 1 << (bit - 64)
		} else {
			delta.Low += 1 << bit
		}
	}
	pcg.Advance(delta)
	advanced := uint128FromDecimal("135275564607035429730177404003164635391")
	if got := pcg.State().State; got != advanced {
		t.Fatalf("advanced state: got %+v, want %+v", got, advanced)
	}
}

func TestPCG64DXSMAdvanceLarge(t *testing.T) {
	pcg, err := NewPCG64DXSM(uint64(38219308213743))
	if err != nil {
		t.Fatal(err)
	}
	initial := uint128FromDecimal("287608843259529770491897792873167516365")
	if got := pcg.State().State; got != initial {
		t.Fatalf("initial state: got %+v, want %+v", got, initial)
	}
	var delta Uint128
	for _, bit := range []uint{96, 64, 32, 16, 8, 4, 2, 1} {
		if bit >= 64 {
			delta.High += 1 << (bit - 64)
		} else {
			delta.Low += 1 << bit
		}
	}
	pcg.Advance(delta)
	advanced := uint128FromDecimal("277778083536782149546677086420637664879")
	if got := pcg.State().State; got != advanced {
		t.Fatalf("advanced state: got %+v, want %+v", got, advanced)
	}
}

func uint128FromDecimal(s string) Uint128 {
	// This test helper is small and intentionally handles only positive decimal
	// integers up to 2**128-1.
	var hi, lo uint64
	for _, ch := range s {
		d := uint64(ch - '0')
		// Multiply hi:lo by 10 using the same 128-bit arithmetic as the code
		// being tested would not provide an independent oracle, so use simple
		// decimal carry propagation here.
		const base = uint64(10)
		loMulHi, loMulLo := mul64Independent(lo, base)
		carry := loMulHi
		lo = loMulLo + d
		if lo < loMulLo {
			carry++
		}
		hi = hi*base + carry
	}
	return Uint128{High: hi, Low: lo}
}

func mul64Independent(a, b uint64) (hi, lo uint64) {
	// Use math/bits indirectly through a 32-bit decomposition to avoid tying
	// the oracle to pcg128Mult64.
	a0, a1 := uint64(uint32(a)), a>>32
	b0, b1 := uint64(uint32(b)), b>>32
	w0 := a0 * b0
	t := a1*b0 + (w0 >> 32)
	w1 := t & 0xffffffff
	w2 := t >> 32
	w1 += a0 * b1
	hi = a1*b1 + w2 + (w1 >> 32)
	lo = a * b
	return hi, lo
}

func TestAdvanceResetsBufferedOutputs(t *testing.T) {
	p64, err := NewPCG64(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	_ = p64.NextUint32()
	if p64.State().HasUint32 == 0 {
		t.Fatal("PCG64 test setup did not buffer a uint32")
	}
	p64.Advance(Uint128{})
	if state := p64.State(); state.HasUint32 != 0 || state.Uinteger != 0 {
		t.Errorf("PCG64 Advance(0): has_uint32 %d uinteger %d", state.HasUint32, state.Uinteger)
	}

	dxsm, err := NewPCG64DXSM(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	_ = dxsm.NextUint32()
	dxsm.Advance(Uint128{})
	if state := dxsm.State(); state.HasUint32 != 0 || state.Uinteger != 0 {
		t.Errorf("PCG64DXSM Advance(0): has_uint32 %d uinteger %d", state.HasUint32, state.Uinteger)
	}

	p, err := NewPhilox(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.NextUint32()
	p.Advance([4]uint64{})
	if state := p.State(); state.HasUint32 != 0 || state.Uinteger != 0 || state.BufferPos != philoxBufferSize || state.Buffer != [4]uint64{} {
		t.Errorf("Philox Advance(0) did not reset buffered state: %+v", state)
	}
}

func TestPhiloxJumpedNegativeMatchesNumPy(t *testing.T) {
	// Reference state produced by NumPy's Philox(counter, key).jumped on
	// counter 2**200+2**127+2**65+2**3+7 and key 2**96+2**33+2**17+2**9.
	key := [2]uint64{8590066176, 4294967296}
	ctr := [4]uint64{15, 9223372036854775810, 0, 256}
	tests := []struct {
		jumps int
		ctr   [4]uint64
	}{
		{-3, [4]uint64{15, 9223372036854775810, 18446744073709551613, 255}},
		{-1, [4]uint64{15, 9223372036854775810, 18446744073709551615, 255}},
		{0, [4]uint64{15, 9223372036854775810, 0, 256}},
		{1, [4]uint64{15, 9223372036854775810, 1, 256}},
		{2, [4]uint64{15, 9223372036854775810, 2, 256}},
	}
	for _, test := range tests {
		got := NewPhiloxWithKeyCounter(key, ctr).Jumped(test.jumps).State()
		if got.Counter != test.ctr || got.Key != key || got.BufferPos != philoxBufferSize {
			t.Errorf("Jumped(%d): got counter %x key %x buffer_pos %d", test.jumps, got.Counter, got.Key, got.BufferPos)
		}
	}
}

func TestPCG64JumpStepNegative(t *testing.T) {
	// Python reduces the arbitrary-precision jump count modulo 2**128 before
	// advancing. These are the modular products for the golden-ratio jump base.
	tests := []struct {
		jumps int
		high  uint64
		low   uint64
	}{
		{-3, 0x255992d382208bbe, 0x2529bedee936a761},
		{-1, 0x61c8864680b583ea, 0x0c633f9fa31237cb},
		{1, 0x9e3779b97f4a7c15, 0xf39cc0605cedc835},
		{2, 0x3c6ef372fe94f82b, 0xe73980c0b9db906a},
	}
	for _, test := range tests {
		if got := pcgJumpStep(test.jumps); got.High != test.high || got.Low != test.low {
			t.Errorf("pcgJumpStep(%d): got %#x:%#x, want %#x:%#x", test.jumps, got.High, got.Low, test.high, test.low)
		}
	}
}

func TestPCG64JumpStepIndependentModularArithmetic(t *testing.T) {
	base := new(big.Int)
	base.SetString("9e3779b97f4a7c15f39cc0605cedc835", 16)
	modulus := new(big.Int).Lsh(big.NewInt(1), 128)
	for _, jumps := range []int{-3, -2, -1, 0, 1, 2, 3, 9223372036854775807, -9223372036854775808} {
		product := new(big.Int).Mul(new(big.Int).Set(base), big.NewInt(int64(jumps)))
		product.Mod(product, modulus)
		want := uint128FromDecimal(product.String())
		if got := pcgJumpStep(jumps); got != want {
			t.Errorf("pcgJumpStep(%d): got %#x:%#x, want %#x:%#x", jumps, got.High, got.Low, want.High, want.Low)
		}
	}

	p64, err := NewPCG64(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip := p64.Jumped(1).Jumped(-1).State(); roundTrip != p64.State() {
		t.Error("PCG64 Jumped(1).Jumped(-1) did not round trip")
	}
	dxsm, err := NewPCG64DXSM(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip := dxsm.Jumped(1).Jumped(-1).State(); roundTrip != dxsm.State() {
		t.Error("PCG64DXSM Jumped(1).Jumped(-1) did not round trip")
	}
}

func TestMT19937StatePositionValidation(t *testing.T) {
	mt, err := NewMT19937(uint64(0xdeadbeaf))
	if err != nil {
		t.Fatal(err)
	}
	state := mt.State()
	bad := state
	bad.Pos = -1
	if err := mt.SetState(bad); err == nil {
		t.Fatal("negative position did not fail")
	}
	bad.Pos = 625
	if err := mt.SetState(bad); err == nil {
		t.Fatal("position 625 did not fail")
	}
	if err := mt.SetState(state); err != nil {
		t.Fatalf("valid position failed: %v", err)
	}
	if got := mt.State().Pos; got != state.Pos {
		t.Fatalf("position after round trip: got %d, want %d", got, state.Pos)
	}
}

func TestPhiloxBufferPositionValidation(t *testing.T) {
	p, err := NewPhilox(uint64(0xdeadbeaf))
	if err != nil {
		t.Fatal(err)
	}
	state := p.State()
	bad := state
	for _, pos := range []int{0, 5} {
		bad.BufferPos = pos
		if err := p.SetState(bad); err == nil {
			t.Fatalf("buffer_pos %d did not fail", pos)
		}
	}
	if err := p.SetState(state); err != nil {
		t.Fatalf("valid buffer_pos failed: %v", err)
	}
}

func TestPhiloxJumpedMatchesAdvance(t *testing.T) {
	p, err := NewPhilox(uint64(1234))
	if err != nil {
		t.Fatal(err)
	}
	for _, jumps := range []int{1, 2, -1, -2} {
		jumped := p.Jumped(jumps)
		advanced := NewPhiloxWithKeyCounter(p.key, p.ctr)
		step := [4]uint64{0, 0, uint64(jumps), 0}
		if jumps < 0 {
			step[3] = ^uint64(0)
		}
		advanced.Advance(step)
		if jumped.State() != advanced.State() {
			t.Errorf("Jumped(%d) state differs from Advance", jumps)
		}
	}

	neg := p.Jumped(-1).State()
	if neg.Counter != [4]uint64{0, 0, ^uint64(0), ^uint64(0)} {
		t.Errorf("Jumped(-1) counter: got %x", neg.Counter)
	}
	if roundTrip := p.Jumped(1).Jumped(-1).State(); roundTrip != p.State() {
		t.Error("Jumped(1).Jumped(-1) did not round trip")
	}
}
