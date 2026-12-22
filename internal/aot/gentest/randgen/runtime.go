package randgen

import _ "embed"

// Runtime are the sources of the module rt that the programs of Script import
// and of the module disturb that it imports.
var Runtime = map[string]string{"rt": rt, "disturb": disturb}

//go:embed rt.py
var rt string

//go:embed disturb.py
var disturb string
