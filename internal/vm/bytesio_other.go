//go:build !darwin && !linux

package vm

// isBytesioCall is false where there is no _io module (see bytesio.go).
func isBytesioCall(vc vectorcallfunc) bool { return false }
