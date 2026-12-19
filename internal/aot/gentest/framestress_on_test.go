//go:build framestress

package gentest_test

// framestress reports the framestress build, whose frame sweep before calls
// drops the caches that the interpreter registers for it (CALL_LEN's among
// them) in the interpreted and the compiled run alike.
const framestress = true
