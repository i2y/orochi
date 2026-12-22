package randgen

import _ "embed"

// Runtime is the source of the module rt that the programs of Script import.
//
//go:embed rt.py
var Runtime string
