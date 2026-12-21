//go:build !darwin && !linux

package vm

// finalizationOrder is finalize_order.go's: without file objects, which
// this platform does not have, the order is that of objs.
func finalizationOrder(ts *ThreadState, objs []Value) []Value { return objs }

// isFileObject is finalize_order.go's.
func isFileObject(v Value) bool { return false }
