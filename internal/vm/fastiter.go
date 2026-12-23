package vm

import (
	"math"

	"github.com/i2y/orochi/internal/bytecode"
)

// fastIterKind tags the built-in iterator types whose next step FOR_ITER
// takes in evalFast, and the generator, which FOR_ITER runs in the same
// loop (CPython's FOR_ITER_GEN). evalFast switches on the tag, which Go
// compiles to a jump table, so an iterator of any other type (enumerate,
// zip) pays one bounds check on its way to the driver, where a chain of
// type comparisons would cost it one comparison per kind. Only types that
// cannot be subclassed carry a tag, so the tag is exact. Dict items are
// taken only when the loop unpacks them (InstrFlagForIterUnpack): a plain
// step makes a tuple, which needs an allocation.
type fastIterKind uint8

const (
	fastIterNone fastIterKind = iota
	fastIterList
	fastIterRange
	fastIterTuple
	fastIterDictKeys
	fastIterDictValues
	fastIterStr
	fastIterBytes
	fastIterByteArray
	fastIterSet
	fastIterListReversed
	fastIterDictItems
	fastIterGen
)

// maxForIterUnpack is the most items forIterUnpack writes for a zip; a zip
// of more iterables takes tp_iternext and the unpacking.
const maxForIterUnpack = 8

// maxForIterZip is the most items of a zip that OpForIterZip takes. It holds
// them in variables until all are in hand, and an array would grow the stack
// frame of evalFast.
const maxForIterZip = 3

// forIterUnpack is the driver's step of a FOR_ITER that carries
// InstrFlagForIterUnpack, for the iterators whose tp_iternext makes a tuple
// of items: an exact enumerate, and an exact zip that is not strict. It
// writes the items into the registers of un, the UnpackSequence after the
// FOR_ITER in, as the unpacking of that tuple would, and the tuple is never
// made: its register gets None first, which only code from marshal can read
// (bytecode's forIterUnpacks). took reports whether it took the step; ended, that the iterator
// returned NULL instead (exhausted, or with an exception set), as
// tp_iternext would have. An iterator it does not take, or an unpacking of
// the wrong length, goes through tp_iternext and the unpacking, which
// raise what they raise. The items are written only once all are in hand,
// as an item past the first may end the iteration.
func forIterUnpack(ts *ThreadState, iter Value, in, un *bytecode.Instr, regs []Value) (took, ended bool) {
	switch Py_TYPE(iter) {
	case &PyEnum_Type:
		if un.C != 2 {
			return false, false
		}
		// enum_next without the tuple.
		en := _enumobject_CAST(iter)
		it := en.en_sit
		item := Py_TYPE(it).TpIternext(ts, it)
		if item.IsNULL() {
			return true, true
		}
		index := en.en_index
		if index == math.MaxInt {
			pair := enum_next_long(ts, en, item)
			if pair.IsNULL() {
				return true, true
			}
			items := asTuple(pair).ObItem
			regs[in.A] = Py_None
			regs[un.A], regs[un.A+1] = items[0], items[1]
			return true, false
		}
		en.en_index = index + 1
		regs[in.A] = Py_None
		regs[un.A], regs[un.A+1] = PyLong_FromSsize_t(index), item
		return true, false
	case &PyZip_Type:
		// zip_next without the tuple; a strict zip's length checks stay
		// in zip_next.
		lz := cast[zipobject](iter.O)
		n := lz.tuplesize
		if lz.strict != 0 || n == 0 || n != int(un.C) || n > maxForIterUnpack {
			return false, false
		}
		var items [maxForIterUnpack]Value
		for i, it := range asTuple(lz.ittuple).ObItem[:n] {
			item := Py_TYPE(it).TpIternext(ts, it)
			if item.IsNULL() {
				return true, true
			}
			items[i] = item
		}
		regs[in.A] = Py_None
		copy(regs[un.A:int(un.A)+n], items[:n])
		return true, false
	}
	return false, false
}
