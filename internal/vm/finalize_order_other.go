//go:build !darwin && !linux

package vm

// finalizationOrder is finalize_order.go's: without file objects, which
// this platform does not have, the order is that of objs.
func finalizationOrder(ts *ThreadState, objs []Value) []Value { return objs }

// isFileObject is finalize_order.go's.
func isFileObject(v Value) bool { return false }

// sortQueued is finalize_writers.go's.
func sortQueued(ts *ThreadState, list []finQueued) { sortBySeq(list) }

// waitsForWriter is finalize_writers.go's.
func (fs *finalizerState) waitsForWriter(ts *ThreadState, may func(q *finQueued) bool) map[*Object]bool {
	return nil
}

// streamInUse is finalize_writers.go's.
func (fs *finalizerState) streamInUse(ts *ThreadState, o *Object) bool { return false }

// needReach is finalize_order.go's.
type needReach struct {
	ts   *ThreadState
	need func(o *Object) bool
}

func (r *needReach) refers(o *Object) bool { return true }
