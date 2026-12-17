package orochi

import "github.com/i2y/orochi/internal/vm"

// SetMemoryLimit limits the memory of the process to limit bytes and
// returns the previous limit. Past the limit, Python code raises
// MemoryError, as CPython does when an allocation fails, where a Go
// process would otherwise grow until the operating system or the Go
// runtime ends it.
//
// The limit is on the memory that stays in use after a collection of Go's
// garbage: the live objects and the memory that the Go runtime uses beside
// them (stacks, metadata), as Go's memory limit counts it
// (runtime/debug.SetMemoryLimit), without the garbage that waits for a
// collection. It belongs to the process: it counts the allocations of the
// host and of every interpreter. Python code raises MemoryError
//   - in an allocation of 32 KiB or more that would not fit, after a
//     collection that frees what it can: the repetition of a str, bytes or
//     a list, a huge int, the growth of a list, a dict, a set or a
//     bytearray, the reading of a whole file, and
//   - after a collection that leaves the memory over the limit, in each
//     thread of each interpreter at its next check (a backward jump or a
//     call), as a structure grows by small objects.
//
// SetMemoryLimit sets Go's memory limit to limit too, so that the
// collector runs as the memory nears it; a host that wants another Go
// memory limit sets it after this call. math.MaxInt64 is no limit, as at
// the start, and a negative limit leaves the limit as it is, so that
// SetMemoryLimit(-1) returns it.
//
// Python code can catch MemoryError and go on; code that holds on to its
// memory raises it again after each collection. Memory that the Go runtime
// does not allocate is not counted: the maps of the mmap module and the
// memory of SQLite (sqlite3).
func SetMemoryLimit(limit int64) int64 { return vm.PyMem_SetMemoryLimit(limit) }
