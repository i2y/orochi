//go:build linux

package orochi

// filterArchDenied are the system calls of arm64 that the filter must refuse:
// none of its own.
var filterArchDenied = map[string]int{}
