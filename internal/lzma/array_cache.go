// SPDX-License-Identifier: 0BSD
//
// Recycling of the large, pointer-free match-finder and dictionary arrays.
//
// liblzma allocates a window, a hash table and a binary-tree array per
// encoder (hundreds of megabytes at preset 9) and a dictionary per decoder,
// and frees them when the stream ends. In Go a freed array is only reclaimed
// by a later collection, and a new one of that size is zeroed by the
// allocator, so a loop of compressions would keep allocating and clearing
// hundreds of megabytes of garbage. The streams therefore hand their arrays
// back when they end, and the next stream of the same size takes them.
//
// The cache holds the arrays weakly: it keeps nothing alive. An array that
// nobody takes before the next garbage collection is reclaimed like any other
// garbage, so the cache neither retains memory nor raises the heap size the
// collector aims for (a live cache would: orochi runs with GOGC=500). It is
// shared by all CPUs, unlike a sync.Pool, which keeps one copy per P.

package lzma

import (
	"sync"
	"unsafe"
	"weak"
)

type recycledArrayCache struct {
	mu       sync.Mutex
	byteData map[int]weak.Pointer[byte]
	u32Data  map[int]weak.Pointer[uint32]
}

var recycledArrays = recycledArrayCache{
	byteData: make(map[int]weak.Pointer[byte]),
	u32Data:  make(map[int]weak.Pointer[uint32]),
}

// pruneLocked drops the entries whose array a collection has reclaimed.
func (cache *recycledArrayCache) pruneLocked() {
	for size, p := range cache.byteData {
		if p.Value() == nil {
			delete(cache.byteData, size)
		}
	}
	for size, p := range cache.u32Data {
		if p.Value() == nil {
			delete(cache.u32Data, size)
		}
	}
}

// getBytes returns an array of exactly size bytes that a finished stream
// handed back, or nil. Its contents are whatever that stream left in it.
func (cache *recycledArrayCache) getBytes(size int) []byte {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	p, ok := cache.byteData[size]
	if !ok {
		return nil
	}
	delete(cache.byteData, size)
	if v := p.Value(); v != nil {
		return unsafe.Slice(v, size)
	}
	return nil
}

func (cache *recycledArrayCache) getUint32s(size int) []uint32 {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	p, ok := cache.u32Data[size]
	if !ok {
		return nil
	}
	delete(cache.u32Data, size)
	if v := p.Value(); v != nil {
		return unsafe.Slice(v, size)
	}
	return nil
}

// putBytes hands an array back. The caller must not use it afterwards, and
// data must be a whole array as make returned it.
func (cache *recycledArrayCache) putBytes(data []byte) {
	if len(data) == 0 || len(data) != cap(data) {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.pruneLocked()
	if _, exists := cache.byteData[len(data)]; !exists {
		cache.byteData[len(data)] = weak.Make(&data[0])
	}
}

func (cache *recycledArrayCache) putUint32s(data []uint32) {
	if len(data) == 0 || len(data) != cap(data) {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.pruneLocked()
	if _, exists := cache.u32Data[len(data)]; !exists {
		cache.u32Data[len(data)] = weak.Make(&data[0])
	}
}
