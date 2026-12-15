package bzip2

import "sync"

// orochi: C allocates the large arrays of a stream with malloc, which
// neither clears nor touches them: 3.6 MB of tt for a decompressor, 7.5 MB
// (arr1, arr2 and ftab) for a compressor at level 9. Go's make clears
// recycled memory and the first touch of fresh memory faults it in, so a
// stream of a few bytes cost several times what CPython's does. The arrays
// of a finished stream (BZ2_bzDecompressEnd, BZ2_bzCompressEnd) go back to a
// pool, per block size, for the next stream. Nothing relies on their
// contents: C's arrays are uninitialised too.

type compBuffers struct {
	arr1, arr2, ftab []uint32
}

var (
	ttPool   [10]sync.Pool // *[]uint32 of 100000*blockSize100k entries
	compPool [10]sync.Pool // *compBuffers for blockSize100k
)

func getTT(blockSize100k int32) []uint32 {
	if p, ok := ttPool[blockSize100k].Get().(*[]uint32); ok {
		return *p
	}
	return make([]uint32, blockSize100k*100000)
}

func putTT(blockSize100k int32, tt []uint32) {
	if blockSize100k < 1 || blockSize100k > 9 || len(tt) != int(blockSize100k)*100000 {
		return
	}
	ttPool[blockSize100k].Put(&tt)
}

func getCompBuffers(blockSize100k int) *compBuffers {
	if b, ok := compPool[blockSize100k].Get().(*compBuffers); ok {
		return b
	}
	n := 100000 * blockSize100k
	return &compBuffers{
		arr1: make([]uint32, n),
		arr2: make([]uint32, n+BZ_N_OVERSHOOT),
		ftab: make([]uint32, 65537),
	}
}

func putCompBuffers(blockSize100k int, b *compBuffers) {
	if blockSize100k < 1 || blockSize100k > 9 {
		return
	}
	compPool[blockSize100k].Put(b)
}
