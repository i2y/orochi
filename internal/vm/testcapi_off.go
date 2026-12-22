//go:build !testcapi

package vm

// testcapiBuild reports whether this binary has the test modules
// (testcapi.go).
const testcapiBuild = false

// moduleDefTestcapi, moduleTestcapi, typeTestcapi, instExtTestcapi and
// memberDefTestcapi are empty in a normal build: only the test modules of
// the testcapi build define modules and types from slots
// (moduleobject_testcapi.go, typeslots_testcapi.go). They are not the last
// field of their struct, where Go would give them a byte.
type (
	moduleDefTestcapi struct{}
	moduleTestcapi    struct{}
	typeTestcapi      struct{}
	instExtTestcapi   struct{}
	memberDefTestcapi struct{}
)
