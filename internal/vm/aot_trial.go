package vm

import (
	"cmp"
	"slices"
	"time"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// Trials: whether a compiled loop pays that the interpreter enters again and
// again.
//
// The time that compiled code works says little of what the interpreter would
// need for the same: a part of it only moves the registers in and out, and what
// it did before it stopped may have been next to nothing. But the turns of a
// `for` loop over a range, a list, a tuple, a str or a bytes can be counted, by
// its iterator, whoever runs them. So the interpreter runs some turns with the
// compiled code and some without it, in turn, and compares what a turn takes,
// from one jump back to the header to the next. The turns with the compiled code
// are those that it does and those that the interpreter ends for it.
//
// orochi: none of this is CPython's.

// aotTrialTurns is the number of turns after which a trial changes between the
// compiled code and the interpreter (AOTUseClock).
var aotTrialTurns int64 = 64

const (
	// aotTrialParts is how many parts a trial has of each. Their medians are
	// compared: another thread or a collection spoils one of them.
	aotTrialParts = 7
	// aotPassCost is what a jump back takes longer that comes here and enters
	// nothing, against the instruction of a loop that is not compiled.
	aotPassCost = 5 * time.Nanosecond
	// aotTripCost is what a loop loses, as a rule, that is entered and left again
	// at once: how often is worth a trial.
	aotTripCost = 15 * time.Nanosecond
)

// aotTrial is a trial that runs.
type aotTrial struct {
	// The last jump back: its iterator, how far that had come, and the time. No
	// iterator: the next one begins anew. The number is only compared.
	iter uintptr
	pos  int64
	at   time.Duration
	// The part that runs, its turns and their time, and what a turn took in those
	// before: the even ones have the compiled code.
	part  int
	turns int64
	spent time.Duration
	took  [2][aotTrialParts]float64
}

// aotIterAt returns how far the iterator v has come and how many items it has
// left, in any numbers that grow and shrink by one with each; ok is false for one
// that does not tell.
func aotIterAt(v Value) (pos, left int64, ok bool) {
	if v.O == nil {
		return 0, 0, false
	}
	var seq Value
	switch v.O.ObType {
	case &PyRangeIter_Type:
		_, _, n, _ := AOTRangeIterFields(v)
		return -n, n, true
	case &PyListIter_Type:
		if seq, pos, ok = AOTListIterFields(v); ok && pos >= 0 {
			return pos, max(int64(len(asList(seq).ObItem))-pos, 0), true
		}
	case &PyTupleIter_Type:
		if seq, pos, ok = AOTTupleIterFields(v); ok && pos >= 0 {
			return pos, max(int64(len(asTuple(seq).ObItem))-pos, 0), true
		}
	case &PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type:
		if seq, pos, ok = AOTStrIterFields(v); ok && pos >= 0 {
			return pos, max(int64(PyUnicode_GET_LENGTH(asStr(seq)))-pos, 0), true
		}
	case &PyBytesIter_Type:
		if seq, pos, ok = AOTBytesIterFields(v); ok && pos >= 0 {
			return pos, max(int64(len(PyBytes_AS_STRING(seq)))-pos, 0), true
		}
	}
	return pos, 0, ok
}

// aotLoopIter returns the iterator of the loop of frame whose header is the
// instruction at header, or NULL for a loop without one.
func aotLoopIter(frame *_PyInterpreterFrame, code *PyCodeObject, header int) Value {
	if in := &code.code[header]; in.Op.Base() == bytecode.OpForIter {
		return frame.localsplus[in.B]
	}
	return NULL
}

// aotTry is a jump back to the header of the loop l in its trial: it enters the
// compiled code, or leaves the turn to the interpreter (AOTLoopRefused).
func aotTry(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject, l *aotLoopState, way, header int) int {
	t := l.trial
	it := aotLoopIter(frame, code, header)
	pos, left, ok := aotIterAt(it)
	if !ok {
		// The loop runs over something else now.
		l.trial = nil
		l.use.timing, l.use.count, l.use.since = false, 0, 0
		return aotRunLoop(ts, frame, l)
	}
	id, now := uintptr(unsafe.Pointer(it.O)), aotClock()
	compiled := t.part%2 == 0
	if t.iter == id && pos > t.pos {
		spent := now - t.at - aotClockCost()
		if !compiled {
			spent -= aotPassCost
		}
		if t.add(pos-t.pos, spent) {
			if aotTried(ts, code, l, way) {
				return AOTLoopRefused
			}
			if l.trial == nil {
				return aotRunLoop(ts, frame, l)
			}
			compiled = t.part%2 == 0
		}
	}
	t.iter, t.pos, t.at = id, pos, now
	if !compiled {
		return AOTLoopRefused
	}
	at := aotRunLoop(ts, frame, l)
	// The last turns of a loop, after which there is no jump back. The compiled
	// code can have run the loop in other frames, too.
	if at >= 0 && l.trial == t && t.iter == id && t.pos == pos && t.part%2 == 0 {
		if _, now, ok := aotIterAt(it); ok && now == 0 && at == int(code.code[header].C) {
			t.iter = 0
			if t.add(left, aotClock()-t.at-aotClockCost()+aotEnterCost) {
				aotTried(ts, code, l, way)
			}
		}
	}
	return at
}

// add counts the turns of the part that runs, which took the time spent, and
// reports whether they were the last of the trial.
func (t *aotTrial) add(turns int64, spent time.Duration) (last bool) {
	t.turns += turns
	t.spent += spent
	if t.turns < aotTrialTurns {
		return false
	}
	t.took[t.part%2][t.part/2] = float64(t.spent) / float64(t.turns)
	t.part++
	t.turns, t.spent, t.iter = 0, 0, 0
	return t.part == 2*aotTrialParts
}

// loses reports whether the turns took longer with the compiled code.
func (t *aotTrial) loses() bool {
	median := func(xs [aotTrialParts]float64) float64 {
		slices.SortFunc(xs[:], cmp.Compare[float64])
		return xs[aotTrialParts/2]
	}
	return median(t.took[0]) > median(t.took[1])
}

// aotTried ends the trial of l, and reports whether it takes the loop out of
// use. If it does not, the entries are counted again.
func aotTried(ts *ThreadState, code *PyCodeObject, l *aotLoopState, way int) (off bool) {
	t, u := l.trial, &l.use
	l.trial = nil
	if off = t.loses(); off {
		u.timing, u.count, u.since = false, 0, 0
		aotSwitchOff(ts, code, u, way)
		return true
	}
	u.pays()
	return false
}
