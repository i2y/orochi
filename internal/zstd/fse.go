// Go translation of zstd 1.6.0's lib/common/fse.h: Finite State Entropy codec,
// public prototypes declaration (https://github.com/Cyan4973/FiniteStateEntropy).
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

// ---- constants ----

const (
	FSE_MAX_SYMBOL_VALUE      = 255
	FSE_MAX_MEMORY_USAGE      = 14
	FSE_DEFAULT_MEMORY_USAGE  = 13
	FSE_MAX_TABLELOG          = FSE_MAX_MEMORY_USAGE - 2
	FSE_MAX_TABLESIZE         = 1 << FSE_MAX_TABLELOG
	FSE_DEFAULT_TABLELOG      = FSE_DEFAULT_MEMORY_USAGE - 2
	FSE_MIN_TABLELOG          = 5
	FSE_TABLELOG_ABSOLUTE_MAX = 15
	FSE_NCOUNTBOUND           = 512
)

// FSE_BLOCKBOUND is the macro of that name: 4 for the states, and the size of
// the bit container.
func FSE_BLOCKBOUND(size int) int { return size + size>>7 + 4 + bitContainerSize }

func FSE_COMPRESSBOUND(size int) int { return FSE_NCOUNTBOUND + FSE_BLOCKBOUND(size) }

// FSE_TABLESTEP is the distance between two cells of the same symbol when the
// symbols are spread over a table.
func FSE_TABLESTEP(tableSize uint32) uint32 { return tableSize>>1 + tableSize>>3 + 3 }

// FSE_repeat tells if the table of the previous block can be used again.
type FSE_repeat uint8

const (
	FSE_repeat_none  FSE_repeat = iota // cannot use the previous table
	FSE_repeat_check                   // can use the previous table but it must be checked
	FSE_repeat_valid                   // can use the previous table and it is assumed to be valid
)

// ---- symbol compression ----

// FSE_symbolCompressionTransform is the C struct of that name.
type FSE_symbolCompressionTransform struct {
	deltaFindState int32
	deltaNbBits    uint32
}

// FSE_CTable is the compression table.
//
// orochi: in C it is an array of U32 whose size depends on tableLog and
// maxSymbolValue. Here it has one size, that of the largest table zstd builds
// (MaxFSELog and MaxML), so that a copy of the struct is a copy of the table,
// as with C's memcpy, and an index masked with the length of an array needs no
// bounds check.
type FSE_CTable struct {
	tableLog       uint16
	maxSymbolValue uint16
	stateTable     [1 << MaxFSELog]uint16
	symbolTT       [64]FSE_symbolCompressionTransform
}

// FSE_CState is FSE_CState_t. The tables of the state are those of ct.
type FSE_CState struct {
	value    uint32
	stateLog uint32
	ct       *FSE_CTable
}

func FSE_initCState(statePtr *FSE_CState, ct *FSE_CTable) {
	statePtr.value = 1 << (ct.tableLog & 31)
	statePtr.stateLog = uint32(ct.tableLog)
	statePtr.ct = ct
}

// FSE_initCState2 is the same as FSE_initCState, but the first symbol to
// include (which will be the last to be read) uses the smallest state value
// possible, saving the cost of this symbol.
func FSE_initCState2(statePtr *FSE_CState, ct *FSE_CTable, symbol uint32) {
	FSE_initCState(statePtr, ct)
	symbolTT := &ct.symbolTT[symbol&63]
	nbBitsOut := (symbolTT.deltaNbBits + 1<<15) >> 16
	value := nbBitsOut<<16 - symbolTT.deltaNbBits
	statePtr.value = uint32(ct.stateTable[(int32(value>>(nbBitsOut&31))+symbolTT.deltaFindState)&(1<<MaxFSELog-1)])
}

func FSE_encodeSymbol(bitC *BIT_CStream, statePtr *FSE_CState, symbol uint32) {
	symbolTT := &statePtr.ct.symbolTT[symbol&63]
	nbBitsOut := (statePtr.value + symbolTT.deltaNbBits) >> 16
	BIT_addBits(bitC, uint64(statePtr.value), nbBitsOut)
	statePtr.value = uint32(statePtr.ct.stateTable[(int32(statePtr.value>>(nbBitsOut&31))+symbolTT.deltaFindState)&(1<<MaxFSELog-1)])
}

func FSE_flushCState(bitC *BIT_CStream, statePtr *FSE_CState) {
	BIT_addBits(bitC, uint64(statePtr.value), statePtr.stateLog)
	BIT_flushBits(bitC)
}

// FSE_getMaxNbBits is the approximate maximum cost of a symbol, in bits.
// Fractional gets rounded up (a symbol with a normalized frequency of 3 gives
// the same result as a frequency of 2).
//
// note 1 : assume symbolValue is valid (<= maxSymbolValue)
// note 2 : if freq[symbolValue]==0, the result is a fake cost of tableLog+1 bits
func FSE_getMaxNbBits(symbolTT *[64]FSE_symbolCompressionTransform, symbolValue uint32) uint32 {
	return (symbolTT[symbolValue&63].deltaNbBits + 1<<16 - 1) >> 16
}

// FSE_bitCost is the approximate symbol cost, as fractional value, using
// fixed-point format (accuracyLog fractional bits). The notes of
// FSE_getMaxNbBits apply.
func FSE_bitCost(symbolTT *[64]FSE_symbolCompressionTransform, tableLog, symbolValue, accuracyLog uint32) uint32 {
	deltaNbBits := symbolTT[symbolValue&63].deltaNbBits
	minNbBits := deltaNbBits >> 16
	threshold := (minNbBits + 1) << 16
	tableSize := uint32(1) << (tableLog & 31)
	deltaFromThreshold := threshold - (deltaNbBits + tableSize)
	normalizedDeltaFromThreshold := deltaFromThreshold << (accuracyLog & 31) >> (tableLog & 31) // linear interpolation (very approximate)
	bitMultiplier := uint32(1) << (accuracyLog & 31)
	return (minNbBits+1)*bitMultiplier - normalizedDeltaFromThreshold
}

// ---- symbol decompression ----

// FSE_decode is FSE_decode_t, a cell of the decompression table.
type FSE_decode struct {
	newState uint16
	symbol   uint8
	nbBits   uint8
}

// FSE_DState is FSE_DState_t.
type FSE_DState struct {
	state uint64
	table []FSE_decode
}

func FSE_initDState(DStatePtr *FSE_DState, bitD *BIT_DStream, table []FSE_decode, tableLog uint32) {
	DStatePtr.state = BIT_readBits(bitD, tableLog)
	BIT_reloadDStream(bitD)
	DStatePtr.table = table
}

func FSE_decodeSymbol(DStatePtr *FSE_DState, bitD *BIT_DStream) uint8 {
	DInfo := DStatePtr.table[DStatePtr.state]
	lowBits := BIT_readBits(bitD, uint32(DInfo.nbBits))
	DStatePtr.state = uint64(DInfo.newState) + lowBits
	return DInfo.symbol
}
