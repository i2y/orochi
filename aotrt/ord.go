package aotrt

import "github.com/i2y/orochi/internal/vm"

// Ord is ord(v) of the str v; ok is false when v has not one character.
func Ord(v Value) (r int64, ok bool) { return vm.AOTOrd(v) }
