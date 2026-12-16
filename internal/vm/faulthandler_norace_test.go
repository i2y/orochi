//go:build !race && (darwin || linux)

package vm

// faulthandlerRace says that the race detector is on (see
// faulthandler_race_test.go).
const faulthandlerRace = false
