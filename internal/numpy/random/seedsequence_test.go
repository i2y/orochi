package random

import (
	"math/big"
	"testing"
)

func TestSeedSequenceReferenceData(t *testing.T) {
	inputs := [][]uint32{
		{3735928559, 195939070, 229505742, 305419896},
		{3668361503, 4165561550, 1661411377, 3634257570},
		{164546577, 4166754639, 1765190214, 1303880213},
		{446610472, 3941463886, 522937693, 1882353782},
		{1864922766, 1719732118, 3882010307, 1776744564},
		{4141682960, 3310988675, 553637289, 902896340},
		{1134851934, 2352871630, 3699409824, 2648159817},
		{1240956131, 3107113773, 1283198141, 1924506131},
		{2669565031, 579818610, 3042504477, 2774880435},
		{2766103236, 2883057919, 4029656435, 862374500},
	}
	outputs := [][]uint32{
		{3914649087, 576849849, 3593928901, 2229911004},
		{2240804226, 3691353228, 1365957195, 2654016646},
		{3562296087, 3191708229, 1147942216, 3726991905},
		{1403443605, 3591372999, 1291086759, 441919183},
		{1086200464, 2191331643, 560336446, 3658716651},
		{3249937430, 2346751812, 847844327, 2996632307},
		{2584285912, 4034195531, 3523502488, 169742686},
		{959045797, 3875435559, 1886309314, 359682705},
		{3978441347, 432478529, 3223635119, 138903045},
		{296367413, 4262059219, 13109864, 3283683422},
	}
	outputs64 := [][]uint64{
		{2477551240072187391, 9577394838764454085},
		{15854241394484835714, 11398914698975566411},
		{13708282465491374871, 16007308345579681096},
		{15424829579845884309, 1898028439751125927},
		{9411697742461147792, 15714068361935982142},
		{10079222287618677782, 12870437757549876199},
		{17326737873898640088, 729039288628699544},
		{16644868984619524261, 1544825456798124994},
		{1857481142255628931, 596584038813451439},
		{18305404959516669237, 14103312907920476776},
	}
	for i, seed := range inputs {
		ss, err := NewSeedSequence(seed, nil, defaultPoolSize, 0)
		if err != nil {
			t.Fatalf("case %d constructor: %v", i, err)
		}
		state, err := ss.GenerateState32(len(outputs[i]))
		if err != nil {
			t.Fatalf("case %d GenerateState32: %v", i, err)
		}
		for j := range state {
			if state[j] != outputs[i][j] {
				t.Errorf("case %d uint32 word %d: got %d, want %d", i, j, state[j], outputs[i][j])
			}
		}
		state64, err := ss.GenerateState64(len(outputs64[i]))
		if err != nil {
			t.Fatalf("case %d GenerateState64: %v", i, err)
		}
		for j := range state64 {
			if state64[j] != outputs64[i][j] {
				t.Errorf("case %d uint64 word %d: got %d, want %d", i, j, state64[j], outputs64[i][j])
			}
		}
	}
}

func TestSeedSequenceZeroPadding(t *testing.T) {
	ss0, err := NewSeedSequence(uint64(42), nil, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	ss1, err := NewSeedSequence(uint64(42)<<32, nil, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	state0, _ := ss0.GenerateState32(4)
	state1, _ := ss1.GenerateState32(4)
	if equalUint32Slices(state0, state1) {
		t.Fatal("42 and 42<<32 generated the same state")
	}

	expected42 := []uint32{3444837047, 2669555309, 2046530742, 3581440988}
	if !equalUint32Slices(state0, expected42) {
		t.Fatalf("SeedSequence(42): got %v, want %v", state0, expected42)
	}

	spawned, err := NewSeedSequence(uint64(42), []uint64{0}, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	spawnedState, _ := spawned.GenerateState32(4)
	if equalUint32Slices(spawnedState, expected42) {
		t.Fatal("spawn key (0,) did not affect the state")
	}
}

func TestSeedSequenceSpawn(t *testing.T) {
	ss, err := NewSeedSequence([]uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, []uint64{1, 2}, 6, 0)
	if err != nil {
		t.Fatal(err)
	}
	children, err := ss.Spawn(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 10 || ss.NChildrenSpawned != 10 {
		t.Fatalf("got %d children and n_children_spawned %d", len(children), ss.NChildrenSpawned)
	}
	for i, child := range children {
		wantKey := []uint64{1, 2, uint64(i)}
		if len(child.SpawnKey) != len(wantKey) {
			t.Fatalf("child %d key %v, want %v", i, child.SpawnKey, wantKey)
		}
		for j := range wantKey {
			if child.SpawnKey[j] != wantKey[j] {
				t.Fatalf("child %d key %v, want %v", i, child.SpawnKey, wantKey)
			}
		}
	}
	if _, err := ss.Spawn(-1); err == nil {
		t.Fatal("Spawn(-1) did not fail")
	}
}

func TestSeedSequenceNumPyEdgeVectors(t *testing.T) {
	// These vectors were checked against NumPy's Python SeedSequence
	// implementation. They exercise entropy longer than 64 bits, empty
	// sequences, and the zero-padding rule for spawn keys.
	n := new(big.Int)
	n.SetString("1234567890123456789012345678901234567890", 10)
	ss, err := NewSeedSequence(n, nil, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := ss.GenerateState32(4)
	want := []uint32{0x2d7ce235, 0x95075b79, 0xd49a2a7b, 0x5f892b2b}
	if !equalUint32Slices(state, want) {
		t.Errorf("huge entropy state: got %x, want %x", state, want)
	}

	ss, err = NewSeedSequence([]uint64{}, nil, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	state, _ = ss.GenerateState32(4)
	want = []uint32{0xb0f478be, 0xdb2cd7e7, 0x2c71ba49, 0xabf4641a}
	if !equalUint32Slices(state, want) {
		t.Errorf("empty entropy state: got %x, want %x", state, want)
	}

	parent, err := NewSeedSequence([]uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, []uint64{1, 2}, 6, 0)
	if err != nil {
		t.Fatal(err)
	}
	children, err := parent.Spawn(1)
	if err != nil {
		t.Fatal(err)
	}
	state, _ = children[0].GenerateState32(4)
	want = []uint32{0x2682fc03, 0xd19a545e, 0xf4bab327, 0xbcb91dd8}
	if !equalUint32Slices(state, want) {
		t.Errorf("spawned state: got %x, want %x", state, want)
	}
}

func TestSeedSequenceRejectsNestedSequence(t *testing.T) {
	if _, err := NewSeedSequence([]any{[]any{1, 2}, []any{3, 4}}, nil, defaultPoolSize, 0); err == nil {
		t.Fatal("nested sequence did not fail")
	}

	cyclic := make([]any, 1)
	cyclic[0] = cyclic
	if _, err := NewSeedSequence(cyclic, nil, defaultPoolSize, 0); err == nil {
		t.Fatal("cyclic sequence did not fail")
	}

	ss, err := NewSeedSequence(uint64(42), nil, defaultPoolSize, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSeedSequence(ss, nil, defaultPoolSize, 0); err == nil {
		t.Fatal("SeedSequence entropy did not fail")
	}
}

func TestCoerceToUint32ArrayLargeIntegers(t *testing.T) {
	mixed := []any{uint64(12345), bigIntFromHex("10deadbeef"), uint64(67890), uint64(0xdeadbeef)}
	got, err := coerceToUint32Array(mixed)
	if err != nil {
		t.Fatal(err)
	}
	want := []uint32{12345, 3735928559, 16, 67890, 3735928559}
	if !equalUint32Slices(got, want) {
		t.Fatalf("mixed large integers: got %v, want %v", got, want)
	}

	n := new(big.Int)
	n.SetString("1234567890123456789012345678901234567890", 10)
	got, err = coerceToUint32Array(n)
	if err != nil {
		t.Fatal(err)
	}
	want = []uint32{3460238034, 2898026390, 3235640248, 2697535605, 3}
	if !equalUint32Slices(got, want) {
		t.Fatalf("huge integer: got %v, want %v", got, want)
	}
}

func bigIntFromHex(s string) *big.Int {
	n := new(big.Int)
	n.SetString(s, 16)
	return n
}

func equalUint32Slices(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
