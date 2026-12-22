// Recycling of the large arrays, which hold no pointers.
//
// In C a context allocates its tables and buffers (hundreds of megabytes at the
// highest levels) with malloc, and frees them when it is freed. In Go they are
// reclaimed by a later garbage collection only, and the allocator zeroes new
// ones, so a loop of compressions would keep allocating and clearing memory. For
// that reason a context hands them back at the end of each frame, and the next
// frame, of any context, takes them.
//
// The caches hold the memory by weak pointers: what nobody takes before the next
// garbage collection is reclaimed like any other garbage, so they neither retain
// memory nor raise the size of the heap that the collector aims for.

package zstd

import (
	"slices"
	"sync"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bigarray"
)

// cctxWorkPool has the large parts of the contexts that are not in a frame.
//
// One that was used before is as good as a context that is used again in C: the
// indices in its tables are below those of the next frame, so that the tables
// need not be cleared.
type cctxWorkPool struct {
	mu   sync.Mutex
	free []weak.Pointer[cctxWork]
}

var cctxWorks cctxWorkPool

const maxCctxWorks = 64

// get returns a cctxWork whose tables have about the size neededSpace, or a new
// one without tables.
func (pool *cctxWorkPool) get(neededSpace int) *cctxWork {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.prune()
	for i := len(pool.free) - 1; i >= 0; i-- {
		w := pool.free[i].Value()
		if w != nil && len(w.workspace.tables) >= neededSpace && len(w.workspace.tables) <= WORKSPACETOOLARGE_FACTOR*neededSpace {
			pool.free = slices.Delete(pool.free, i, i+1)
			return w
		}
	}
	return new(cctxWork)
}

func (pool *cctxWorkPool) put(w *cctxWork) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.prune()
	if len(pool.free) == maxCctxWorks {
		pool.free = slices.Delete(pool.free, 0, 1)
	}
	pool.free = append(pool.free, weak.Make(w))
}

// prune drops the entries that a collection has reclaimed.
func (pool *cctxWorkPool) prune() {
	pool.free = slices.DeleteFunc(pool.free, func(p weak.Pointer[cctxWork]) bool { return p.Value() == nil })
}

// byteArrayPool has arrays by their size.
type byteArrayPool struct {
	mu   sync.Mutex
	free map[int][]weak.Pointer[byte]
}

var byteArrays = byteArrayPool{free: map[int][]weak.Pointer[byte]{}}

// get returns an array of the size, which may have any contents, or nil if the
// memory limit refuses it.
func (pool *byteArrayPool) get(size int) []byte {
	if b := pool.take(size); b != nil {
		return b
	}
	if bigarray.Refused(size) {
		return nil
	}
	return bigarray.Make[byte](size)
}

func (pool *byteArrayPool) take(size int) []byte {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for free := pool.free[size]; len(free) > 0; {
		p := free[len(free)-1].Value()
		free = free[:len(free)-1]
		pool.free[size] = free
		if p != nil {
			return unsafe.Slice(p, size)
		}
	}
	return nil
}

// put hands back an array of get. The caller must not use it afterwards.
func (pool *byteArrayPool) put(b []byte) {
	if len(b) == 0 {
		return
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for size, free := range pool.free {
		free = slices.DeleteFunc(free, func(p weak.Pointer[byte]) bool { return p.Value() == nil })
		if len(free) == 0 {
			delete(pool.free, size)
		} else {
			pool.free[size] = free
		}
	}
	pool.free[len(b)] = append(pool.free[len(b)], weak.Make(&b[0]))
}
