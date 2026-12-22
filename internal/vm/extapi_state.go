// Per-interpreter state of the extension modules, in internal/vm and outside:
// the slot in which a module keeps what C keeps in its module state or in
// static variables (orochi: a function has no module argument from which it
// could find the state, and interpreters that run in parallel cannot share
// globals). A state is part of its interpreter and is freed with it.

package vm

import (
	"sync/atomic"
	"unsafe"
)

// interpSlotCount is the number of InterpSlots made.
var interpSlotCount atomic.Int32

// InterpSlot is a per-interpreter slot that holds a *T, nil until Set.
// Make one per extension in a package-level variable or from an init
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
