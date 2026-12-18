// Per-interpreter state of Go packages outside internal/vm: the slot in
// which an extension module keeps what C keeps in static variables, for
// functions that have no module argument (orochi: CPython extensions that
// support several interpreters keep it in their module state; C code that
// does not, such as NumPy's, keeps it in globals, which interpreters that
// run in parallel cannot share).

package vm

import (
	"sync/atomic"
	"unsafe"
)

// interpSlotCount is the number of InterpSlots made.
var interpSlotCount atomic.Int32

// InterpSlot is a per-interpreter slot that holds a *T, nil until Set.
// Make one per extension in a package-level variable from an init
// function. Get and Set are called with the interpreter's GIL held.
type InterpSlot[T any] struct{ index int }

// NewInterpSlot returns a new slot.
func NewInterpSlot[T any]() InterpSlot[T] {
	return InterpSlot[T]{index: int(interpSlotCount.Add(1)) - 1}
}

// Get returns the value of the slot in the interpreter of ts, or nil.
func (s InterpSlot[T]) Get(ts *ThreadState) *T {
	slots := ts.interp.extSlots
	if s.index < len(slots) {
		return (*T)(slots[s.index])
	}
	return nil
}

// Set sets the value of the slot in the interpreter of ts.
func (s InterpSlot[T]) Set(ts *ThreadState, v *T) {
	interp := ts.interp
	if s.index >= len(interp.extSlots) {
		slots := make([]unsafe.Pointer, interpSlotCount.Load())
		copy(slots, interp.extSlots)
		interp.extSlots = slots
	}
	interp.extSlots[s.index] = unsafe.Pointer(v)
}
