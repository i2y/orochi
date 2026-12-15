// SPDX-License-Identifier: 0BSD
//
// Bounded recycling of the large, pointer-free match-finder and dictionary
// arrays. Unlike sync.Pool this cache is shared by all CPUs: a preset-9
// encoder uses hundreds of megabytes of virtual memory, and per-CPU pool
// copies would multiply that memory rather than reuse it.

package lzma

import "sync"

const recycledArraysMaxBytes = 1 << 30

type recycledArrayKind uint8

const (
	recycledBytes recycledArrayKind = iota
	recycledUint32s
)

type recycledArrayKey struct {
	kind recycledArrayKind
	size int
}

type recycledArrayCache struct {
	mu       sync.Mutex
	total    int64
	order    []recycledArrayKey
	byteData map[int][]byte
	u32Data  map[int][]uint32
}

var recycledArrays = recycledArrayCache{
	byteData: make(map[int][]byte),
	u32Data:  make(map[int][]uint32),
}

// emptyLocked drops every unused array. Active arrays are not in the maps, so
// collection of one cannot race with its use by a stream.
func (cache *recycledArrayCache) emptyLocked() {
	cache.total = 0
	cache.order = nil
	cache.byteData = make(map[int][]byte)
	cache.u32Data = make(map[int][]uint32)
}

// FlushRecycledArrays drops every unused match-finder and dictionary array.
// The VM calls it immediately before the runtime collection of gc.collect so
// that collection can reclaim the arrays in the same cycle. Arrays in active
// streams are not in the cache and are unaffected.
func FlushRecycledArrays() {
	recycledArrays.mu.Lock()
	defer recycledArrays.mu.Unlock()
	recycledArrays.emptyLocked()
}

func recycledArrayByteSize(key recycledArrayKey) int64 {
	if key.kind == recycledUint32s {
		return int64(key.size) * 4
	}
	return int64(key.size)
}

func (cache *recycledArrayCache) removeLocked(key recycledArrayKey) {
	for i, old := range cache.order {
		if old == key {
			copy(cache.order[i:], cache.order[i+1:])
			cache.order = cache.order[:len(cache.order)-1]
			break
		}
	}
	if key.kind == recycledUint32s {
		delete(cache.u32Data, key.size)
	} else {
		delete(cache.byteData, key.size)
	}
	cache.total -= recycledArrayByteSize(key)
}

func (cache *recycledArrayCache) getBytes(size int) []byte {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if data, ok := cache.byteData[size]; ok {
		cache.removeLocked(recycledArrayKey{recycledBytes, size})
		return data
	}
	return nil
}

func (cache *recycledArrayCache) getUint32s(size int) []uint32 {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if data, ok := cache.u32Data[size]; ok {
		cache.removeLocked(recycledArrayKey{recycledUint32s, size})
		return data
	}
	return nil
}

func (cache *recycledArrayCache) putLocked(key recycledArrayKey) bool {
	need := recycledArrayByteSize(key)
	if need <= 0 || need > recycledArraysMaxBytes {
		return false
	}
	for cache.total+need > recycledArraysMaxBytes && len(cache.order) != 0 {
		cache.removeLocked(cache.order[0])
	}
	if cache.total+need > recycledArraysMaxBytes {
		return false
	}
	cache.order = append(cache.order, key)
	cache.total += need
	return true
}

func (cache *recycledArrayCache) putBytes(data []byte) {
	size := len(data)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, exists := cache.byteData[size]; exists {
		return
	}
	if cache.putLocked(recycledArrayKey{recycledBytes, size}) {
		cache.byteData[size] = data
	}
}

func (cache *recycledArrayCache) putUint32s(data []uint32) {
	size := len(data)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, exists := cache.u32Data[size]; exists {
		return
	}
	if cache.putLocked(recycledArrayKey{recycledUint32s, size}) {
		cache.u32Data[size] = data
	}
}
