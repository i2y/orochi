package aotrt

import "github.com/i2y/orochi/internal/vm"

// The exact deques of the module collections. Where ok is false, the
// interpreter does the operation.

// AsDeque returns v and whether v is an exact deque.
func AsDeque(v Value) (Value, bool) { return vm.AOTAsDeque(v) }

// NewDeque is deque(maxlen=maxlen), or deque() where maxlen is -1.
func NewDeque(maxlen int64) Value { return vm.AOTNewDeque(maxlen) }

// DequeOf is deque(v, maxlen), or deque(v) where maxlen is -1.
func DequeOf(ts *Thread, v Value, maxlen int64) (Value, bool) { return vm.AOTDequeOf(ts, v, maxlen) }

// DequeLen is len(d).
func DequeLen(d Value) int64 { return vm.AOTDequeLen(d) }

// DequeAppend is d.append(x), and DequeAppendLeft d.appendleft(x).
func DequeAppend(ts *Thread, d, x Value)     { vm.AOTDequeAppend(ts, d, x) }
func DequeAppendLeft(ts *Thread, d, x Value) { vm.AOTDequeAppendLeft(ts, d, x) }

// DequePop is d.pop(), and DequePopLeft d.popleft(). ok is false for an empty
// deque.
func DequePop(ts *Thread, d Value) (x Value, ok bool)     { return vm.AOTDequePop(ts, d) }
func DequePopLeft(ts *Thread, d Value) (x Value, ok bool) { return vm.AOTDequePopLeft(ts, d) }

// DequeBack gives d the item x back that DequePop took off, and DequeBackLeft
// the one of DequePopLeft.
func DequeBack(ts *Thread, d, x Value)     { vm.AOTDequeBack(ts, d, x) }
func DequeBackLeft(ts *Thread, d, x Value) { vm.AOTDequeBackLeft(ts, d, x) }

// DequeItem is d[i], and DequeSetItem d[i] = x. ok is false for an index out of
// range.
func DequeItem(d Value, i int64) (x Value, ok bool)    { return vm.AOTDequeItem(d, i) }
func DequeSetItem(d Value, i int64, x Value) (ok bool) { return vm.AOTDequeSetItem(d, i, x) }

// DequeExtend is d.extend(v), and DequeExtendLeft d.extendleft(v).
func DequeExtend(ts *Thread, d, v Value) (ok bool)     { return vm.AOTDequeExtend(ts, d, v) }
func DequeExtendLeft(ts *Thread, d, v Value) (ok bool) { return vm.AOTDequeExtendLeft(ts, d, v) }

// DequeCopy is d.copy(), DequeReverse d.reverse(), DequeClear d.clear() and
// DequeRotate d.rotate(n).
func DequeCopy(ts *Thread, d Value) Value      { return vm.AOTDequeCopy(ts, d) }
func DequeReverse(ts *Thread, d Value)         { vm.AOTDequeReverse(ts, d) }
func DequeClear(ts *Thread, d Value)           { vm.AOTDequeClear(ts, d) }
func DequeRotate(ts *Thread, d Value, n int64) { vm.AOTDequeRotate(ts, d, n) }

// DequeEqual is a == b of two deques.
func DequeEqual(a, b Value) (r, ok bool) { return vm.AOTDequeEqual(a, b) }
