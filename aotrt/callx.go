package aotrt

import "github.com/i2y/orochi/internal/vm"

// The arguments of a call of a compiled function that its call leaves out or
// collects.

// Default returns the default of the parameter i of fn, which can be given by
// position, or NULL when fn has none now: code can replace func.__defaults__.
func Default(fn *Function, i int) Value { return vm.AOTDefault(fn, i) }

// KwDefault returns the default of the keyword-only parameter i of fn, or NULL
// when fn has none now.
func KwDefault(ts *Thread, fn *Function, i int) Value { return vm.AOTKwDefault(ts, fn, i) }

// KwDict returns the new dict of a **kwargs parameter: items are a name (a
// str of the call instruction), its value, the next name and so on.
func KwDict(ts *Thread, items ...Value) Value { return vm.AOTKwDict(ts, items...) }
