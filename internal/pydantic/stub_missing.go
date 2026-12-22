// Stand-ins, until val_missing_sentinel.go is there.

package pydantic

import "github.com/i2y/orochi/internal/vm"

var missingSlot = vm.NewInterpSlot[Value]()

// missingSentinel is get_missing_sentinel_object: pydantic_core.MISSING.
func missingSentinel(ts *TS) (Value, bool) {
	return importSlot(ts, missingSlot, "pydantic_core", "MISSING")
}

// importSlot is PyOnceLock::import for any object: the attribute name of the
// module, which slot keeps from the first call on. It returns false with an
// exception set when the import fails.
func importSlot(ts *TS, slot vm.InterpSlot[Value], module, name string) (Value, bool) {
	if v := slot.Get(ts); v != nil {
		return *v, true
	}
	v := vm.PyImport_ImportModuleAttrString(ts, module, name)
	if v.IsNULL() {
		return vm.NULL, false
	}
	slot.Set(ts, &v)
	return v, true
}
