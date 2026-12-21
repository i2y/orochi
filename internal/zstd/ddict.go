// Go translation of zstd 1.6.0's lib/decompress/zstd_ddict.c, and of
// ZSTD_loadDEntropy of zstd_decompress.c: dictionaries for decompression.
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

// DDict is ZSTD_DDict, a digested dictionary. It is immutable, so contexts of
// several goroutines may use one at the same time.
type DDict struct {
	dictContent    []byte // complete dictionary, including any header
	dictHeaderSize int    // excluded from matchable history
	entropy        *entropyDTables
	dictID         uint32
}

// notADict stands for the buffers of the output where DCtx remembers which
// dictionary a segment is.
var notADict DDict

// owner is what DCtx remembers for the content of ddict. An empty dictionary has
// a NULL content in C, which is also the address of no segment.
func (ddict *DDict) owner() *DDict {
	if len(ddict.dictContent) == 0 {
		return nil
	}
	return ddict
}

// DictID is ZSTD_getDictID_fromDDict.
func (ddict *DDict) DictID() uint32 {
	if ddict == nil {
		return 0
	}
	return ddict.dictID
}

// loadDEntropy reads the entropy tables of a dictionary, which must have the
// magic number, and returns the size of the header with the tables.
func loadDEntropy(entropy *entropyDTables, dict []byte) (int, ErrorCode) {
	if len(dict) <= 8 {
		return 0, Error_dictionary_corrupted
	}
	ip := 8 // skip header = magic + dictID

	hSize, code := HUF_readDTableX2(&entropy.hufTable, dict[ip:])
	if code != 0 {
		return 0, Error_dictionary_corrupted
	}
	ip += hSize

	for _, t := range []struct {
		table            *seqTable
		maxValue, maxLog uint32
		baseValue        []uint32
		nbAdditionalBits []uint8
	}{
		{&entropy.OFTable, MaxOff, OffFSELog, OF_base[:], OF_bits[:]},
		{&entropy.MLTable, MaxML, MLFSELog, ML_base[:], ML_bits[:]},
		{&entropy.LLTable, MaxLL, LLFSELog, LL_base[:], LL_bits[:]},
	} {
		var nCount [MaxSeq + 1]int16
		maxValue, tableLog, headerSize, code := FSE_readNCount(nCount[:], t.maxValue, dict[ip:])
		if code != 0 || maxValue > t.maxValue || tableLog > t.maxLog {
			return 0, Error_dictionary_corrupted
		}
		buildFSETable(t.table, nCount[:maxValue+1], t.baseValue, t.nbAdditionalBits, tableLog)
		ip += headerSize
	}

	if ip+12 > len(dict) {
		return 0, Error_dictionary_corrupted
	}
	dictContentSize := len(dict) - (ip + 12)
	for i := range entropy.rep {
		rep := readLE32(dict, ip)
		ip += 4
		if rep == 0 || uint64(rep) > uint64(dictContentSize) {
			return 0, Error_dictionary_corrupted
		}
		entropy.rep[i] = rep
	}
	return ip, 0
}

func (ddict *DDict) loadEntropy(contentType dictContentType) ErrorCode {
	if contentType == dct_rawContent {
		return 0
	}
	dict := ddict.dictContent
	if len(dict) < 8 || readLE32(dict, 0) != MAGIC_DICTIONARY {
		if contentType == dct_fullDict {
			return Error_dictionary_corrupted // only accept specified dictionaries
		}
		return 0 // pure content mode
	}
	ddict.dictID = readLE32(dict, FRAMEIDSIZE)

	// load entropy tables
	entropy := new(entropyDTables)
	headerSize, code := loadDEntropy(entropy, dict)
	if code != 0 {
		return Error_dictionary_corrupted
	}
	ddict.dictHeaderSize = headerSize
	ddict.entropy = entropy
	return 0
}

func createDDict_advanced(dict []byte, loadMethod dictLoadMethod, contentType dictContentType) (*DDict, ErrorCode) {
	if loadMethod == dlm_byCopy {
		dict = append([]byte(nil), dict...)
	}
	ddict := &DDict{dictContent: dict}
	if code := ddict.loadEntropy(contentType); code != 0 {
		return nil, code
	}
	return ddict, 0
}

// CreateDDict is ZSTD_createDDict: it creates a digested dictionary from a copy
// of dict. The result is nil for a dictionary that is corrupted.
func CreateDDict(dict []byte) *DDict {
	ddict, _ := createDDict_advanced(dict, dlm_byCopy, dct_auto)
	return ddict
}

// copyDDictParameters is ZSTD_copyDDictParameters.
func (dctx *DCtx) copyDDictParameters(ddict *DDict) {
	dctx.dictID = ddict.dictID
	dctx.prefix = ddict.dictContent
	dctx.prefixStart = ddict.dictHeaderSize
	dctx.previousDstEnd = len(ddict.dictContent)
	dctx.prefixOwner = ddict.owner()
	dctx.extSize = 0
	dctx.extOwner = ddict.owner()
	if ddict.entropy != nil {
		dctx.litEntropy = true
		dctx.fseEntropy = true
		dctx.LLTptr = &ddict.entropy.LLTable
		dctx.MLTptr = &ddict.entropy.MLTable
		dctx.OFTptr = &ddict.entropy.OFTable
		dctx.HUFptr = &ddict.entropy.hufTable
		dctx.entropy.rep = ddict.entropy.rep
	} else {
		dctx.litEntropy = false
		dctx.fseEntropy = false
	}
}
