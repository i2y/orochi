package asgi

import (
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// hand is a thread of the loop's own, for the functions that a library would run in
// threads of its own (orochi._anyio). It waits in Go, and gets its functions from
// there, one at a time: the loop wakes it when it lets go of the GIL, and not earlier,
// and no queue and no lock of Python is between the two.
//
// The driver starts the thread, which calls next() again and again. The GIL guards
// the fields.
type hand struct {
	vm.Object
	w       *worker
	ts      *vm.ThreadState // the thread, after its first next()
	call    *job            // what it is to do next
	running *job            // what it does now
	turn    chan struct{}   // capacity 1: call is there, or the crew is dismissed
	idle    bool            // it is in the crew
	since   time.Time       // the time when it became idle
	timer   *time.Timer     // delivers at the earliest when it has been idle for long enough
}

// crew has the threads that are idle, the one that became so last at the end. That
// one gets the next function, so that those which are not needed end.
type crew struct {
	idle      []*hand
	most      time.Duration // an idle thread ends after so long
	dismissed bool
}

func handOf(self vm.Value) *hand { return vm.ObjectOf[hand](self) }

var handMethods = []vm.PyMethodDef{
	{MlName: "next", MlMeth: vm.MethNoargs(handNext), MlFlags: vm.METH_NOARGS},
	{MlName: "returned", MlMeth: vm.MethO(handReturned), MlFlags: vm.METH_O},
	{MlName: "raised", MlMeth: vm.MethO(handRaised), MlFlags: vm.METH_O},
	{MlName: "leave", MlMeth: vm.MethNoargs(handLeave), MlFlags: vm.METH_NOARGS},
}

// workerCall is call(item, start): a thread of the crew gets the tuple item, of which
// item[1] is the function and item[2] the tuple of its arguments. If none is idle,
// start(hand) starts one. The loop lets the thread run for a moment. It returns the job,
// which can be over.
func workerCall(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	w := workerOf(self)
	if len(args) != 2 || !vm.PyTuple_Check(args[0]) || vm.PyTuple_Size(ts, args[0]) < 3 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "call() takes a tuple with a function and its arguments, and a function that starts a thread")
		return vm.NULL
	}
	if w.crew.dismissed {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "the event loop is closed")
		return vm.NULL
	}
	item := args[0]
	j := &job{Object: vm.Object{ObType: &jobType}, w: w, item: item,
		callee: vm.CalleeKey(vm.PyTuple_GetItem(ts, item, 1), vm.PyTuple_GetItem(ts, item, 2))}
	h := w.crew.take()
	if h == nil {
		h = &hand{Object: vm.Object{ObType: &handType}, w: w, call: j, turn: make(chan struct{}, 1)}
		if vm.PyObject_CallOneArg(ts, args[1], vm.ValueOf(h)).IsNULL() {
			return vm.NULL
		}
		return vm.ValueOf(j)
	}
	h.call = j
	if !w.hands(ts, j) {
		h.rouse()
		return vm.ValueOf(j)
	}
	w.handed = j
	result, took := w.handOver.WaitFor(ts, h.ts, h.turn)
	w.handed = nil
	w.ended(j.callee, result, took)
	return vm.ValueOf(j)
}

// take returns an idle thread, or nil.
func (c *crew) take() *hand {
	n := len(c.idle) - 1
	if n < 0 {
		return nil
	}
	h := c.idle[n]
	c.idle[n] = nil
	c.idle = c.idle[:n]
	h.idle = false
	return h
}

// remove takes h, which ends, out of the idle ones.
func (c *crew) remove(h *hand) {
	for i, other := range c.idle {
		if other == h {
			c.idle = append(c.idle[:i], c.idle[i+1:]...)
			break
		}
	}
	h.idle = false
}

// workerIdle is idle(seconds): a thread that has been idle for so long ends.
func workerIdle(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	seconds := vm.PyFloat_AsDouble(ts, arg)
	if seconds == -1 && vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	if !(seconds > 0) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "idle() takes a positive number")
		return vm.NULL
	}
	workerOf(self).crew.most = time.Duration(min(seconds, 1e9) * 1e9)
	return vm.Py_None
}

// workerDismiss is dismiss(): the loop is closed, and the threads end.
func workerDismiss(ts *vm.ThreadState, self vm.Value) vm.Value {
	c := &workerOf(self).crew
	c.dismissed = true
	for h := c.take(); h != nil; h = c.take() {
		h.rouse()
	}
	return vm.Py_None
}

// handNext is next(): the last job is over, and the thread waits for the next one,
// whose item it returns, or None when it is to end.
func handNext(ts *vm.ThreadState, self vm.Value) vm.Value {
	h := handOf(self)
	if h.ts == nil {
		h.ts = ts
	} else if h.ts != ts {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "next() is for the thread itself")
		return vm.NULL
	}
	c := &h.w.crew
	if j := h.running; j != nil {
		h.running = nil
		h.rests(c)
		h.over(ts, j)
	}
	for {
		if j := h.call; j != nil {
			h.call = nil
			item := j.item
			j.item = vm.NULL
			if j.state == jobPending {
				j.state = jobRunning
				h.running = j
				return item
			}
			h.rests(c) // the job was cancelled
			continue
		}
		if c.dismissed {
			c.remove(h)
			return vm.Py_None
		}
		h.rests(c)
		switch vm.PyThread_WaitChan(ts, h.turn, nil, h.timer.C) {
		case vm.WaitTimeout:
			if h.call != nil {
				continue
			}
			if rest := c.most - time.Since(h.since); rest > 0 {
				h.timer.Reset(rest)
				continue
			}
			c.remove(h)
			return vm.Py_None
		case vm.WaitInterrupted:
			if vm.PyErr_CheckSignals(ts) != 0 {
				return vm.NULL
			}
		}
	}
}

// rouse wakes the thread, or lets it not wait. One that has seen its call without
// having waited leaves the word in the channel, so this must not wait for room.
func (h *hand) rouse() {
	select {
	case h.turn <- struct{}{}:
	default:
	}
}

// rests puts h among the idle threads.
func (h *hand) rests(c *crew) {
	if h.idle || h.call != nil || c.dismissed {
		return
	}
	h.idle, h.since = true, time.Now()
	c.idle = append(c.idle, h)
	if h.timer == nil {
		h.timer = time.NewTimer(c.most)
	}
}

// over ends the job with what returned or raised has noted.
func (h *hand) over(ts *vm.ThreadState, j *job) {
	state, result, exc := jobReturned, j.result, j.exception
	if !exc.IsNULL() {
		state, result = jobRaised, vm.NULL
	} else if result.IsNULL() {
		result = vm.Py_None
	}
	if j.end(ts, state, result, exc).IsNULL() {
		vm.PyErr_WriteUnraisable(ts, vm.ValueOf(h))
	}
}

// handReturned is returned(result): the result of the function, before next().
func handReturned(ts *vm.ThreadState, self, result vm.Value) vm.Value {
	if j := handOf(self).running; j != nil {
		j.result = result
	}
	return vm.Py_None
}

// handRaised is raised(exception): what the function has raised.
func handRaised(ts *vm.ThreadState, self, exc vm.Value) vm.Value {
	if j := handOf(self).running; j != nil {
		j.exception = exc
	}
	return vm.Py_None
}

// handLeave is leave(): the thread ends, after next() has returned None or because
// of an exception. No job is left behind.
func handLeave(ts *vm.ThreadState, self vm.Value) vm.Value {
	h := handOf(self)
	h.w.crew.remove(h)
	if h.timer != nil {
		h.timer.Stop()
	}
	for _, j := range []*job{h.running, h.call} {
		if j != nil && !j.over() {
			if j.result.IsNULL() && j.exception.IsNULL() {
				j.exception = vm.PyObject_CallOneArg(ts, vm.ValueOf(vm.PyExc_RuntimeError), vm.PyUnicode_FromString("the thread of the function has ended"))
				if j.exception.IsNULL() {
					return vm.NULL
				}
			}
			h.over(ts, j)
		}
	}
	h.running, h.call = nil, nil
	return vm.Py_None
}
