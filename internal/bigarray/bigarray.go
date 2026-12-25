// Package bigarray knows the large arrays without pointers that the
// compressors have: match finder tables, windows and buffers, hundreds of
// megabytes at the highest levels.
//
// They need care that Go's runtime does not give by itself. The collector aims
// for a heap that is a multiple of the live one, so a table of 640 MB lets
// gigabytes of garbage pile up although it costs the collector nothing: there
// is nothing in it to mark. Live gives their size to who sets the pace of the
// collector (internal/vm/gcpace.go). And an allocation that does not fit ends
// the process, where C's malloc returns NULL: Refused asks the memory limit
// first.
package bigarray

import (
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"
)

// minSize is the size in bytes from which an array counts as large. What the
// smaller ones add to the heap does not matter.
const minSize = 1 << 20

type array struct {
	p    weak.Pointer[byte]
	size int
}

var (
	mu     sync.Mutex
	arrays []array
	// making is the bytes of the arrays that Make is allocating.
	making atomic.Int64
	// pruneAt is the length of arrays at which Make drops the dead ones.
	pruneAt = 64

	limit atomic.Pointer[func(size int) bool]
)

// Make returns make([]E, n) and notes the array, if it is large, without keeping
// it alive. E has no pointers.
func Make[E any](n int) []E {
	size := n * int(unsafe.Sizeof(*new(E)))
	if size < minSize {
		return make([]E, n)
	}
	// The allocation can start a collection, which may end while make still
	// clears the array and counts it as live: it is in making until then.
	making.Add(int64(size))
	made := false
	defer func() {
		if !made { // make panics when there can be no such array
			making.Add(-int64(size))
		}
	}()
	s := make([]E, n)
	p := weak.Make((*byte)(unsafe.Pointer(unsafe.SliceData(s))))
	mu.Lock()
	defer mu.Unlock()
	making.Add(-int64(size))
	made = true
	if len(arrays) >= pruneAt {
		prune()
		pruneAt = max(64, 2*len(arrays))
	}
	arrays = append(arrays, array{p, size})
	return s
}

// prune drops the arrays that a collection has reclaimed. mu is held.
func prune() {
	arrays = slices.DeleteFunc(arrays, func(a array) bool { return a.p.Value() == nil })
}

// Live returns the bytes of the large arrays that the last collection of Go's
// garbage left, and of those allocated since.
func Live() int {
	mu.Lock()
	defer mu.Unlock()
	prune()
	total := int(making.Load())
	for _, a := range arrays {
		total += a.size
	}
	return total
}

// SetLimit sets the function that says whether size more bytes are too much for
// the memory limit of the process. It may be called on any goroutine.
func SetLimit(refused func(size int) bool) { limit.Store(&refused) }

// Refused reports whether an allocation of size bytes has to fail.
func Refused(size int) bool {
	refused := limit.Load()
	return refused != nil && size > 0 && (*refused)(size)
}
