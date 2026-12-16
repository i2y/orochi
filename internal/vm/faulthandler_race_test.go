//go:build race && (darwin || linux)

package vm

// faulthandlerRace says that the race detector is on: the watchdog thread
// of dump_traceback_later reads the frames of the running threads without
// the GIL, as CPython's does (it is there to report a program that holds
// the GIL), and the detector reports those reads.
const faulthandlerRace = true
