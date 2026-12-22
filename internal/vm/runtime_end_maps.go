// The mapped memory of the process, for the end of a run by a memory fault
// (runtime_end.go): only a fault in it ends the run. A fault anywhere else is
// a mistake in Go code, which says nothing about the memory that the other
// interpreters and the program still use, and ends the process as before.

package vm

import (
	"os"
	"sort"
	"sync"
)

// mappedRanges are the addresses at which mmap and SQLite have mapped memory
// so far, as sorted ranges of whole pages that do not touch one another. A
// range stays when its mapping goes: the fault is looked up after the
// deferred calls of the thread, and by then the mapping can have been
// collected. The kernel uses the addresses again, so the ranges stay few.
var mappedRanges struct {
	mu sync.Mutex
	r  []mappedRange
}

type mappedRange struct{ start, end uintptr }

// mapped_add records the mapping of size bytes at addr.
func mapped_add(addr, size uintptr) {
	page := uintptr(os.Getpagesize())
	n := mappedRange{addr &^ (page - 1), (addr + size + page - 1) &^ (page - 1)}
	m := &mappedRanges
	m.mu.Lock()
	defer m.mu.Unlock()
	// The ranges from i to j touch the new one, which takes their place.
	i := sort.Search(len(m.r), func(i int) bool { return m.r[i].end >= n.start })
	j := i
	for ; j < len(m.r) && m.r[j].start <= n.end; j++ {
		n.start = min(n.start, m.r[j].start)
		n.end = max(n.end, m.r[j].end)
	}
	if j == i+1 && m.r[i] == n {
		return
	}
	m.r = append(m.r[:i], append([]mappedRange{n}, m.r[j:]...)...)
}

// mapped_has reports whether addr is in mapped memory.
func mapped_has(addr uintptr) bool {
	m := &mappedRanges
	m.mu.Lock()
	defer m.mu.Unlock()
	i := sort.Search(len(m.r), func(i int) bool { return m.r[i].end > addr })
	return i < len(m.r) && m.r[i].start <= addr
}
