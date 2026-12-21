// Translation of SeedSequence in numpy/random/bit_generator.pyx from NumPy 2.5.5.
//
// SeedSequence is derived from Melissa E. O'Neill's C++11 std::seed_seq
// implementation. Copyright (c) 2015 Melissa E. O'Neill; copyright (c) 2019
// NumPy Developers. Distributed under the MIT license notice carried by
// bit_generator.pyx (in section 3.8 of THIRD_PARTY_NOTICES.md) and the
// licenses in LICENSE.txt and LICENSE.md.

package random

import (
	"errors"
	"fmt"
	"math/big"
	"reflect"
)

const (
	defaultPoolSize = 4
	initA           = uint32(0x43b0d7e5)
	multA           = uint32(0x931e8875)
	initB           = uint32(0x8b51f9dd)
	multB           = uint32(0x58f38ded)
	mixMultL        = uint32(0xca01f9dd)
	mixMultR        = uint32(0x4973f715)
	xshift          = 16
)

// SeedSequence translates numpy.random.SeedSequence. Unlike the Python
// constructor, nil entropy is an error here: reading OS entropy is deliberately
// outside this package's scope, so the caller must supply the entropy.
//
// Entropy may be a non-negative integer of any signed or unsigned integer
// type, *big.Int, or a sequence (slice/array) whose elements are integers or
// *big.Int. As in NumPy, each large integer is decomposed into little-endian
// uint32 words before mixing.
type SeedSequence struct {
	Entropy          any
	SpawnKey         []uint64
	PoolSize         int
	NChildrenSpawned int

	pool []uint32
}

// NewSeedSequence translates SeedSequence.__init__ in bit_generator.pyx. The
// spawn key entries are small non-negative integers in normal use; they are
// stored as uint64 because Go does not have Python's arbitrary-precision int.
func NewSeedSequence(entropy any, spawnKey []uint64, poolSize, nChildrenSpawned int) (*SeedSequence, error) {
	if poolSize == 0 {
		poolSize = defaultPoolSize
	}
	if poolSize < defaultPoolSize {
		return nil, fmt.Errorf("the size of the entropy pool should be at least %d", defaultPoolSize)
	}
	if entropy == nil {
		return nil, errors.New("entropy must be supplied; OS entropy is outside this package's scope")
	}
	if nChildrenSpawned < 0 {
		return nil, errors.New("n_children_spawned must be non-negative")
	}
	key := append([]uint64(nil), spawnKey...)
	ss := &SeedSequence{
		Entropy:          entropy,
		SpawnKey:         key,
		PoolSize:         poolSize,
		NChildrenSpawned: nChildrenSpawned,
		pool:             make([]uint32, poolSize),
	}
	assembled, err := ss.getAssembledEntropy()
	if err != nil {
		return nil, err
	}
	ss.mixEntropy(ss.pool, assembled)
	return ss, nil
}

// Pool returns a copy of the uint32 entropy pool. NumPy exposes this array as
// the attribute named pool.
func (ss *SeedSequence) Pool() []uint32 {
	return append([]uint32(nil), ss.pool...)
}

func hashmix(value uint32, hashConst *uint32) uint32 {
	// We are modifying the multiplier as we go along, so it is input-output.
	value ^= *hashConst
	*hashConst *= multA
	value *= *hashConst
	value ^= value >> xshift
	return value
}

func mix(x, y uint32) uint32 {
	result := mixMultL*x - mixMultR*y
	result ^= result >> xshift
	return result
}

func (ss *SeedSequence) mixEntropy(mixer, entropyArray []uint32) {
	hashConst := initA

	// Add in the entropy up to the pool size.
	for i := range mixer {
		if i < len(entropyArray) {
			mixer[i] = hashmix(entropyArray[i], &hashConst)
		} else {
			// Our pool size is bigger than our entropy, so just keep
			// running the hash out.
			mixer[i] = hashmix(0, &hashConst)
		}
	}

	// Mix all bits together so late bits can affect earlier bits.
	for iSrc := range mixer {
		for iDst := range mixer {
			if iSrc != iDst {
				mixer[iDst] = mix(mixer[iDst], hashmix(mixer[iSrc], &hashConst))
			}
		}
	}

	// Add any remaining entropy, mixing each new entropy word with each
	// pool word.
	for iSrc := len(mixer); iSrc < len(entropyArray); iSrc++ {
		for iDst := range mixer {
			mixer[iDst] = mix(mixer[iDst], hashmix(entropyArray[iSrc], &hashConst))
		}
	}
}

func (ss *SeedSequence) getAssembledEntropy() ([]uint32, error) {
	runEntropy, err := coerceToUint32Array(ss.Entropy)
	if err != nil {
		return nil, err
	}
	spawnEntropy, err := coerceToUint32Array(ss.SpawnKey)
	if err != nil {
		return nil, err
	}
	if len(spawnEntropy) > 0 && len(runEntropy) < ss.PoolSize {
		diff := ss.PoolSize - len(runEntropy)
		padded := make([]uint32, len(runEntropy)+diff)
		copy(padded, runEntropy)
		runEntropy = padded
	}
	entropyArray := make([]uint32, 0, len(runEntropy)+len(spawnEntropy))
	entropyArray = append(entropyArray, runEntropy...)
	entropyArray = append(entropyArray, spawnEntropy...)
	return entropyArray, nil
}

// GenerateState32 translates generate_state(n_words, np.uint32).
func (ss *SeedSequence) GenerateState32(nWords int) ([]uint32, error) {
	if nWords < 0 {
		return nil, errors.New("n_words must be non-negative")
	}
	hashConst := initB
	state := make([]uint32, nWords)
	for iDst := 0; iDst < nWords; iDst++ {
		dataVal := ss.pool[iDst%len(ss.pool)]
		dataVal ^= hashConst
		hashConst *= multB
		dataVal *= hashConst
		dataVal ^= dataVal >> xshift
		state[iDst] = dataVal
	}
	return state, nil
}

// GenerateState64 translates generate_state(n_words, np.uint64). The Cython
// implementation first generates pairs of uint32 words and then views each
// pair as one little-endian uint64.
func (ss *SeedSequence) GenerateState64(nWords int) ([]uint64, error) {
	if nWords < 0 {
		return nil, errors.New("n_words must be non-negative")
	}
	state32, err := ss.GenerateState32(nWords * 2)
	if err != nil {
		return nil, err
	}
	out := make([]uint64, nWords)
	for i := range out {
		out[i] = uint64(state32[2*i]) | uint64(state32[2*i+1])<<32
	}
	return out, nil
}

// Spawn translates SeedSequence.spawn.
func (ss *SeedSequence) Spawn(nChildren int) ([]*SeedSequence, error) {
	if nChildren < 0 {
		return nil, errors.New("n_children must be non-negative")
	}
	seqs := make([]*SeedSequence, 0, nChildren)
	for i := ss.NChildrenSpawned; i < ss.NChildrenSpawned+nChildren; i++ {
		key := append(append([]uint64(nil), ss.SpawnKey...), uint64(i))
		child, err := NewSeedSequence(ss.Entropy, key, ss.PoolSize, 0)
		if err != nil {
			return nil, err
		}
		seqs = append(seqs, child)
	}
	ss.NChildrenSpawned += nChildren
	return seqs, nil
}

func coerceToUint32Array(x any) ([]uint32, error) {
	if x == nil {
		return nil, errors.New("expected non-negative integer")
	}
	if bi, ok := x.(*big.Int); ok {
		return intToUint32ArrayBig(bi)
	}

	v := reflect.ValueOf(x)
	if !v.IsValid() {
		return nil, errors.New("expected non-negative integer")
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return intToUint32ArraySigned(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return intToUint32ArrayUnsigned(v.Uint())
	case reflect.Slice, reflect.Array:
		out := make([]uint32, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			elem := v.Index(i)
			if elem.Kind() == reflect.Interface {
				elem = elem.Elem()
			}
			var sub []uint32
			var err error
			if elem.IsValid() && elem.Type() == reflect.TypeOf((*big.Int)(nil)) {
				sub, err = intToUint32ArrayBig(elem.Interface().(*big.Int))
			} else {
				sub, err = coerceToUint32ArrayValue(elem)
			}
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("SeedSequence expects int or sequence of ints for entropy, not %T", x)
	}
}

func coerceToUint32ArrayValue(v reflect.Value) ([]uint32, error) {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return intToUint32ArraySigned(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return intToUint32ArrayUnsigned(v.Uint())
	case reflect.Pointer:
		if v.Type() == reflect.TypeOf((*big.Int)(nil)) && !v.IsNil() {
			return intToUint32ArrayBig(v.Interface().(*big.Int))
		}
	case reflect.Slice, reflect.Array:
		return nil, errors.New("SeedSequence does not accept nested sequences")
	}
	return nil, fmt.Errorf("SeedSequence expects int or sequence of ints, not element of kind %s", v.Kind())
}

func intToUint32ArraySigned(n int64) ([]uint32, error) {
	if n < 0 {
		return nil, errors.New("expected non-negative integer")
	}
	return intToUint32ArrayUnsigned(uint64(n))
}

func intToUint32ArrayUnsigned(n uint64) ([]uint32, error) {
	if n == 0 {
		return []uint32{0}, nil
	}
	arr := make([]uint32, 0, 2)
	for n > 0 {
		arr = append(arr, uint32(n&0xffffffff))
		n >>= 32
	}
	return arr, nil
}

func intToUint32ArrayBig(n *big.Int) ([]uint32, error) {
	if n == nil || n.Sign() < 0 {
		return nil, errors.New("expected non-negative integer")
	}
	if n.Sign() == 0 {
		return []uint32{0}, nil
	}
	words := n.Bits()
	out := make([]uint32, 0, len(words)*2)
	mask := new(big.Int).SetUint64(0xffffffff)
	tmp := new(big.Int).Set(n)
	for tmp.Sign() > 0 {
		low := new(big.Int).And(tmp, mask)
		out = append(out, uint32(low.Uint64()))
		tmp.Rsh(tmp, 32)
	}
	return out, nil
}
