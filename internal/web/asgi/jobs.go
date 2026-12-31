package asgi

import (
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// job is a function that the loop has given to a thread. Python code of the
// driver (orochi._asgi) makes it, and it is there in the place of the
// concurrent.futures.Future of the function: it has the methods that a thread of
// a ThreadPoolExecutor and the executor call. The program gets the future of the
// loop, and never sees the job.
//
// The GIL guards the fields.
type job struct {
	vm.Object
	w         *worker
	callee    uintptr // stands for the function
	state     jobState
	result    vm.Value
	exception vm.Value
	then      vm.Value // called with the job once it is over, or NULL
	item      vm.Value // for a thread of the crew: what it is to do
}

type jobState uint8

const (
	jobPending jobState = iota
	jobRunning
	jobCancelled
	jobReturned
	jobRaised
)

func (j *job) over() bool { return j.state >= jobCancelled }

func jobOf(self vm.Value) *job { return vm.ObjectOf[job](self) }

var jobMethods = []vm.PyMethodDef{
	{MlName: "set_running_or_notify_cancel", MlMeth: vm.MethNoargs(jobSetRunning), MlFlags: vm.METH_NOARGS},
	{MlName: "set_result", MlMeth: vm.MethO(jobSetResult), MlFlags: vm.METH_O},
	{MlName: "set_exception", MlMeth: vm.MethO(jobSetException), MlFlags: vm.METH_O},
	{MlName: "cancel", MlMeth: vm.MethNoargs(jobCancel), MlFlags: vm.METH_NOARGS},
	{MlName: "then", MlMeth: vm.MethO(jobThen), MlFlags: vm.METH_O},
	{MlName: "_get_snapshot", MlMeth: vm.MethNoargs(jobSnapshot), MlFlags: vm.METH_NOARGS},
	{MlName: "over", MlMeth: vm.MethNoargs(jobOver), MlFlags: vm.METH_NOARGS},
	{MlName: "outcome", MlMeth: vm.MethNoargs(jobOutcome), MlFlags: vm.METH_NOARGS},
}

// jobSetRunning is set_running_or_notify_cancel(): the thread that calls it
// runs the function now, unless the job is cancelled.
func jobSetRunning(ts *vm.ThreadState, self vm.Value) vm.Value {
	j := jobOf(self)
	switch j.state {
	case jobCancelled:
		return vm.Py_False
	case jobPending:
		j.state = jobRunning
		if j.w.handed == j {
			j.w.handOver.Begin(ts)
		}
		return vm.Py_True
	}
	vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Future in unexpected state")
	return vm.NULL
}

func jobSetResult(ts *vm.ThreadState, self, result vm.Value) vm.Value {
	return jobOf(self).end(ts, jobReturned, result, vm.NULL)
}

func jobSetException(ts *vm.ThreadState, self, exc vm.Value) vm.Value {
	return jobOf(self).end(ts, jobRaised, vm.NULL, exc)
}

// jobCancel is cancel(): the function will not run, unless it does already.
func jobCancel(ts *vm.ThreadState, self vm.Value) vm.Value {
	switch j := jobOf(self); j.state {
	case jobPending:
		if j.end(ts, jobCancelled, vm.NULL, vm.NULL).IsNULL() {
			return vm.NULL
		}
		fallthrough
	case jobCancelled:
		return vm.Py_True
	}
	return vm.Py_False
}

// end ends the job, and calls then.
func (j *job) end(ts *vm.ThreadState, state jobState, result, exc vm.Value) vm.Value {
	if j.over() {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Future in unexpected state")
		return vm.NULL
	}
	j.state, j.result, j.exception = state, result, exc
	if j.w.handed == j {
		j.w.handOver.End(ts)
	}
	then := j.then
	if then.IsNULL() {
		return vm.Py_None
	}
	j.then = vm.NULL
	if vm.PyObject_CallOneArg(ts, then, vm.ValueOf(j)).IsNULL() {
		return vm.NULL
	}
	return vm.Py_None
}

// jobThen is then(callback): callback is called with the job at its end, by the
// thread that ends it, or now if it is over.
func jobThen(ts *vm.ThreadState, self, callback vm.Value) vm.Value {
	j := jobOf(self)
	if j.over() {
		return vm.PyObject_CallOneArg(ts, callback, self)
	}
	j.then = callback
	return vm.Py_None
}

// jobSnapshot is concurrent.futures.Future's _get_snapshot(): whether the job is
// over, whether it is cancelled, its result and its exception.
func jobSnapshot(ts *vm.ThreadState, self vm.Value) vm.Value {
	j := jobOf(self)
	result, exc := vm.Py_None, vm.Py_None
	switch j.state {
	case jobReturned:
		result = j.result
	case jobRaised:
		exc = j.exception
	}
	return vm.PyTuple_Pack(vm.PyBool_FromLong(j.over()), vm.PyBool_FromLong(j.state == jobCancelled), result, exc)
}

// jobOver is over(): whether the job is over.
func jobOver(ts *vm.ThreadState, self vm.Value) vm.Value {
	return vm.PyBool_FromLong(jobOf(self).over())
}

// jobOutcome is outcome(): it returns the result, or raises the exception, and
// the job forgets it.
func jobOutcome(ts *vm.ThreadState, self vm.Value) vm.Value {
	j := jobOf(self)
	result, exc := j.result, j.exception
	j.result, j.exception = vm.NULL, vm.NULL
	if !exc.IsNULL() {
		vm.PyErr_SetRaisedException(ts, exc)
		return vm.NULL
	}
	if result.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "the job has no result")
	}
	return result
}

const (
	// handOverStep is the time after which a step of a task that hands the GIL
	// over again and again does so no more, but goes through the loop: the other
	// tasks have their turn. It has room for the queries of a request to a database
	// at hand, which are the quicker the less the requests get in each other's way.
	handOverStep = time.Millisecond
	// handOverRound is the time that hand-overs may take in a round of the loop,
	// which then looks at its timers and sockets: a switch interval.
	handOverRound = vm.DEFAULT_INTERVAL * time.Microsecond
	// maxHandOverSkips is the largest number of calls of a function that are not
	// handed over after one for which the loop let go of the GIL in vain.
	maxHandOverSkips = 63
)

// handOvers is what a worker knows of its hand-overs.
type handOvers struct {
	handOver vm.GILHandOver
	handed   *job // the job of the hand-over that is under way

	// Of the round of the loop: the time that they have taken, and the task whose
	// step made the last one, with the time of the first of that step.
	round     time.Duration
	step      vm.Value
	stepStart time.Time

	// slow has the functions whose hand-overs were in vain, each in the place that
	// its callee gives: a function that sleeps, waits for a database, writes to a disk
	// or computes in Go without the GIL gains nothing, and costs the loop two switches of
	// threads. So does one whose thread is busy with others, as when all requests share one:
	// it runs them the quicker the more the loop gives it at once. A second function in the
	// same place takes it.
	slow [64]slowCallee

	// anyio says that AnyIO's threads have been looked at (findAnyIO).
	anyio bool
}

// slowCallee is a function that was not done when the loop took the GIL again.
type slowCallee struct {
	callee uintptr
	// skip calls are not handed over: skips, which doubles with each hand-over
	// that is in vain, and becomes smaller with the others.
	skip, skips uint8
}

func (h *handOvers) slowOf(callee uintptr) *slowCallee {
	return &h.slow[(callee>>4^callee>>10)%uintptr(len(h.slow))]
}

// newRound says that the loop has come to its select.
func (h *handOvers) newRound() {
	h.round, h.step, h.stepStart = 0, vm.NULL, time.Time{}
}

// may reports whether the loop may hand the GIL over now, in the step of task.
func (h *handOvers) may(task vm.Value) bool {
	if h.round >= handOverRound {
		return false
	}
	now := time.Now()
	if h.stepStart.IsZero() || !vm.Is(h.step, task) {
		h.step, h.stepStart = task, now
	} else if now.Sub(h.stepStart) >= handOverStep {
		return false
	}
	return true
}

// tries reports whether a call of callee is handed over, after those that were in vain.
func (h *handOvers) tries(callee uintptr) bool {
	if s := h.slowOf(callee); s.callee == callee && s.skip > 0 {
		s.skip--
		return false
	}
	return true
}

// ended notes how a hand-over to callee has ended.
func (h *handOvers) ended(callee uintptr, result int, took time.Duration) {
	h.round += took
	s := h.slowOf(callee)
	switch result {
	case vm.HandOverEnded:
		if s.callee == callee {
			s.skips -= (s.skips + 3) / 4
		}
	default:
		if s.callee != callee {
			*s = slowCallee{callee: callee}
		}
		s.skips = min(2*s.skips+1, maxHandOverSkips)
		s.skip = s.skips
	}
}

// workerJob is job(func, args): a new job, for a call of func with the tuple args.
func workerJob(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "job() takes 2 arguments")
		return vm.NULL
	}
	return vm.ValueOf(&job{Object: vm.Object{ObType: &jobType}, w: workerOf(self), callee: vm.CalleeKey(args[0], args[1])})
}

// workerHandOver is hand_over(job): a thread is about to run the job, and the loop
// lets it, for a moment. It returns whether the job is over.
func workerHandOver(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	w := workerOf(self)
	if vm.Py_TYPE(arg) != &jobType || jobOf(arg).w != w {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "hand_over() takes a job of the worker")
		return vm.NULL
	}
	j := jobOf(arg)
	if w.hands(ts, j) {
		w.handed = j
		result, took := w.handOver.Wait(ts)
		w.handed = nil
		w.ended(j.callee, result, took)
	}
	return vm.PyBool_FromLong(j.over())
}

// workerKeep is keep(job): the threads that are there for the job are busy, and the loop
// keeps the GIL. It returns whether the job is over, as hand_over() does.
func workerKeep(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	w := workerOf(self)
	if vm.Py_TYPE(arg) != &jobType || jobOf(arg).w != w {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "keep() takes a job of the worker")
		return vm.NULL
	}
	j := jobOf(arg)
	if w.tries(j.callee) {
		w.ended(j.callee, vm.HandOverNone, 0)
	}
	return vm.PyBool_FromLong(j.over())
}

// hands reports whether the loop, whose thread is ts, hands the GIL over for the job.
func (w *worker) hands(ts *vm.ThreadState, j *job) bool {
	return ts == w.ts && w.handed == nil && j.state == jobPending && w.may(vm.PyThreadState_AsyncioTask(ts)) && w.tries(j.callee)
}

// findAnyIO looks for AnyIO's module for asyncio. AnyIO has functions of its own that
// give a thread something to do, which the module orochi._anyio replaces. The loop calls it
// when a thread has woken it, so that a program without threads does not pay.
func (w *worker) findAnyIO(ts *vm.ThreadState) {
	module := vm.PyDict_GetItemString(ts, vm.ValueOf(vm.PyImport_GetModuleDict(ts)), "anyio._backends._asyncio")
	if module.IsNULL() || vm.Is(module, vm.Py_None) {
		return
	}
	result := vm.NULL
	if driver := vm.PyImport_ImportModule(ts, "orochi._asgi"); !driver.IsNULL() {
		if use := vm.PyObject_GetAttrString(ts, driver, "_use_anyio"); !use.IsNULL() {
			result = vm.PyObject_Vectorcall(ts, use, []vm.Value{vm.ValueOf(w), module}, nil)
		}
	}
	if result.IsNULL() {
		vm.PyErr_WriteUnraisable(ts, vm.ValueOf(w))
	}
	w.anyio = !vm.Is(result, vm.Py_False)
}
