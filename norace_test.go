//go:build !race

package orochi

// raceEnabled reports whether the tests run under the race detector, which
// makes the children of the ChildProcess backend several times slower.
const raceEnabled = false
