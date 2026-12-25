package orochi

import (
	"context"
	"errors"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// Code with an await at its top level, and tools that the code awaits.
//
// An Execute compiles its code with PyCF_ALLOW_TOP_LEVEL_AWAIT. When the code
// has an await of its own, outside a function, evaluating it gives a coroutine,
// which awaitSource runs as asyncio.run does: on an event loop that is made for
// it, whose tasks, asynchronous generators and executor end with it. Other code
// has no event loop and does not import asyncio.
//
// The limits of an Execute interrupt the code with KeyboardInterrupt
// (internal/vm/cancel.go). asyncio.run makes a cancellation of the main task of
// it. Here the code gets the interrupt itself where it waits, as code without an
// event loop does, and cannot swallow it. The loop goes on while the handlers of
// the code run, within the grace.

// awaitModule is the __name__ of the code of awaitSource, by which its frames
// are found in the tracebacks.
const awaitModule = "orochi._await"

// awaitSource is the class whose instance runs the code of an Execute that has
// a top-level await. module and expr are the statements and the last expression,
// or None; outside, handles and waiting are those of vm.PyInterruptHelpers_New,
// and end_waits ends the waits of the calls of asynchronous tools at the gate.
const awaitSource = `
import sys
if 'asyncio' not in sys.modules:
    # A limit that interrupts the import of asyncio leaves its submodules, with
    # which a second import fails.
    for name in list(sys.modules):
        if name == '_asyncio' or str(name).startswith('asyncio.'):
            del sys.modules[name]

import asyncio, collections, contextvars, functools
from asyncio import base_events, constants, events, taskgroups, tasks

CO_COROUTINE = 0x80
GROUP_END = taskgroups.TaskGroup._aexit.__code__


class Main:
    """The coroutine of the main task: that of the code, which raises exc instead
    of the next CancelledError when interrupt() has set it."""

    interrupted = False
    exc = None

    def __init__(self, coro):
        self.coro = coro

    def __await__(self):
        return self

    def __getattr__(self, name):
        return getattr(self.coro, name)  # cr_frame and so on, for repr() and stacks

    def send(self, value):
        if self.interrupted:
            return self.resume(self.coro.send, value)
        return self.coro.send(value)

    def throw(self, *exc):
        if self.interrupted:
            return self.resume(self.coro.throw, *exc)
        return self.coro.throw(*exc)

    def close(self):
        return self.coro.close()

    def resume(self, step, *args):
        if self.exc is not None:
            step, args, self.exc = self.coro.throw, (self.exc,), None
        return outside(step, *args)


async def main(module, expr, namespace):
    value = eval(module, namespace)
    if module.co_flags & CO_COROUTINE:
        await value
    if expr is None:
        return None
    value = eval(expr, namespace)
    if expr.co_flags & CO_COROUTINE:
        value = await value
    return value


def of_the_code(tb):
    """Return tb without the frames at its start that are of the event loop, or
    of a coroutine function of a tool."""
    while tb is not None:
        name = tb.tb_frame.f_globals.get('__name__')
        if name not in (__name__, 'selectors', 'orochi._async') and not str(name).startswith('asyncio.'):
            break
        tb = tb.tb_next
    return tb


def close(loop):
    """Close loop, also when an interrupt has cut off its close() before."""
    try:
        loop.close()
    except Exception:
        # It cannot begin again, as it has closed what it reads first.
        base_events.BaseEventLoop.close(loop)
        loop.close()
    for name in ('_ssock', '_csock', '_selector'):
        part = getattr(loop, name, None)
        if part is not None:
            part.close()


class Loop:
    """The event loop of the code of one run."""

    loop = task = main = None
    exc = None  # the interrupt that ended the loop, which run() raises
    where = None  # the traceback of what waited when it came, after the end of the code
    waits = generators = ()
    endings = {}  # the coroutines that finish() has made

    def run(self, module, expr, namespace):
        self.endings = collections.defaultdict()
        self.loop = loop = asyncio.new_event_loop()
        events.set_event_loop(loop)
        context = contextvars.copy_context()
        self.main = Main(main(module, expr, namespace))
        self.task = loop.create_task(self.main, context=context)
        try:
            try:
                value = loop.run_until_complete(self.task)
            except KeyboardInterrupt as exc:
                self.exc = exc
                if not self.task.done():
                    self.interrupt(exc)
                raise
            finally:
                # What the code set, such as the context of decimal, stays.
                for var, value_ in context.items():
                    if var.get(self) is not value_:
                        var.set(value_)
        except BaseException as exc:
            tb = exc.__traceback__
            self.shutdown()
            exc.__traceback__ = tb  # another task can have raised it meanwhile
            raise
        self.shutdown()
        return value

    def interrupt(self, exc):
        """Raise exc, which ended the loop, where the main task waits, and run the
        loop until that task has ended. The caller handles exc meanwhile, so that
        it is not raised again in the loop."""
        self.main.interrupted = True
        tb = exc.__traceback__ = of_the_code(exc.__traceback__)
        if self.handles(self.task):
            tb = None
        else:
            self.raise_in_main(exc)
            self.task.cancel()
        try:
            self.finish(self.task)
        finally:
            if tb is not None:
                exc.__traceback__ = tb  # it came in another task

    def handles(self, task):
        """Report whether the code of task handles the interrupt."""
        coro = self.main.coro if task is self.task else task.get_coro()
        return self.exc is not None and handles(coro, self.exc)

    def cancel(self, waits):
        """Cancel tasks, but not those that handle the interrupt: it ends them."""
        for task in waits:
            if not self.handles(task):
                task.cancel()

    def raise_in_main(self, exc):
        """Let the main task raise exc where it waits, when it is cancelled."""
        tb = waiting(self.main.coro)
        while tb is not None and tb.tb_next is not None:
            tb = tb.tb_next
        if tb is None or tb.tb_frame.f_code is not GROUP_END:
            self.main.exc = exc
            return
        # It waits for the tasks of a TaskGroup, which raises exc when they have
        # ended, as when one of them raised it.
        group = tb.tb_frame.f_locals['self']
        if group._base_error is None:
            group._base_error = exc
        group._aborting = True
        self.cancel(group._tasks)

    def retrieve(self):
        """Take the exception of the main task, which run() raises: the task has
        nothing to report when it is collected."""
        task = self.task
        if task is not None and task.done() and not task.cancelled():
            task.exception()

    def shutdown(self):
        """End the loop as asyncio.run does."""
        loop = self.loop
        self.retrieve()
        for handle in getattr(loop, '_ready', ()):
            # The end of the main task stops the loop, which an interrupt can have
            # ended before that.
            if getattr(handle, '_callback', None) is base_events._run_until_complete_cb:
                handle.cancel()
        self.waits = tasks.all_tasks(loop)
        self.generators = list(getattr(loop, '_asyncgens', ()))
        try:
            if self.waits:
                end_waits()
                self.cancel_waits()
        finally:
            try:
                self.finish(loop.shutdown_asyncgens)
            finally:
                self.finish(loop.shutdown_default_executor, constants.THREAD_JOIN_TIMEOUT)
        events.set_event_loop(None)
        loop.close()
        self.loop = None

    def cancel_waits(self):
        """Cancel the tasks that are left and wait for their ends."""
        waits = list(self.waits)
        self.cancel(waits)
        try:
            self.finish(tasks.gather(*waits, return_exceptions=True))
        finally:
            for task in waits:
                if not task.done() or task.cancelled() or task.exception() is None:
                    continue
                if isinstance(task.exception(), (KeyboardInterrupt, SystemExit)):
                    continue  # it ended the loop
                self.loop.call_exception_handler({
                    'message': 'unhandled exception during asyncio.run() shutdown',
                    'exception': task.exception(),
                    'task': task,
                })

    def finish(self, work, *args):
        """Run the loop until work is done: a future, or the coroutine that
        work(*args) returns. An interrupt or SystemExit that ends the loop before
        that is raised then, but not self.exc, which a caller handles and raises.
        The first interrupt cancels what work waits for. The handlers of all tasks
        run, within the grace."""
        if not asyncio.isfuture(work):
            # The dict makes the coroutine and keeps it without a look for the
            # interrupt, as the end of a call and a loop over an iterator have:
            # release() closes the coroutine when nothing has awaited it.
            self.endings.default_factory = functools.partial(work, *args)
            work = self.endings[len(self.endings)]
        future = tasks.ensure_future(work, loop=self.loop)
        left = None
        while True:
            try:
                self.loop.run_until_complete(future)
            except KeyboardInterrupt as exc:
                if self.exc is None:
                    self.exc = exc
                    if not future.done():
                        self.where = self.stack()
                        waits = getattr(future, '_fut_waiter', None) or future
                        self.cancel(getattr(waits, '_children', (future,)))
                        self.finish(future)
                    raise
                if exc is not self.exc:
                    left = exc
            except SystemExit as exc:
                left = exc
            except asyncio.CancelledError:
                pass  # of work, by the interrupt
            if future.done():
                break
        if left is not None:
            raise left

    def stack(self):
        """Return the traceback of where the code waits, or has ended, or None."""
        if self.where is not None:
            return self.where
        if not self.task.done():
            return of_the_code(waiting(self.main.coro))
        for coro in (*[task.get_coro() for task in self.waits if not task.done()], *self.generators):
            tb = of_the_code(waiting(coro))
            if tb is not None:
                return tb
        if not self.task.cancelled() and self.task.exception() is not None:
            return of_the_code(self.task.exception().__traceback__)

    def release(self):
        """End a loop whose shutdown was interrupted, or did not begin."""
        loop = self.loop
        if loop is None:
            return
        self.retrieve()
        if self.task is None and self.main is not None:
            self.main.close()  # nothing has begun it
        if events._get_running_loop() is loop:
            tasks._swap_current_task(loop, None)
        if loop.is_running():
            loop._run_forever_cleanup()
        left = tasks.all_tasks(loop)
        for task in left:
            task._log_destroy_pending = False
        events._set_running_loop(None)
        events.set_event_loop(None)
        close(loop)
        self.loop = None
        # Nothing may have begun those of finish().
        for coro in (*self.endings.values(), *[task.get_coro() for task in left]):
            try:
                coro.close()
            except BaseException:
                pass
`

// awaitCode runs the statements module and the last expression expr of an
// Execute, one of which has a top-level await, and returns the value of expr.
// expr is invalid when there is none.
func (e *Executor) awaitCode(t *Thread, module, expr, globals Object) (Object, error) {
	if !e.awaitLoop.valid() {
		if err := e.loadAwait(t); err != nil {
			if c := vm.PyThreadState_Cancellation(t.ts); c != nil && c.Interrupted() != nil {
				// A limit came in the import of asyncio, before the code began.
				if exc := e.ownException(err); exc != nil {
					vm.PyException_SetTraceback(t.ts, exc.Object.value, vm.Py_None)
				}
			}
			return Object{}, err
		}
	}
	if !expr.valid() {
		expr = t.wrap(vm.Py_None)
	}
	loop, err := t.Call(e.awaitLoop)
	if err != nil {
		return Object{}, err
	}
	e.loop = loop // until it has ended (releaseLoop)
	value, err := t.CallMethod(loop, "run", module, expr, globals)
	if err != nil {
		return Object{}, err
	}
	e.loop = Object{}
	return value, nil
}

// loadAwait takes the class of awaitSource. It imports asyncio.
func (e *Executor) loadAwait(t *Thread) error {
	code, err := t.Compile(awaitSource, "<"+awaitModule+">", "exec")
	if err != nil {
		return err
	}
	outside, handles, waiting := vm.PyInterruptHelpers_New()
	endWaits := vm.PyCFunction_NewEx(&vm.PyMethodDef{
		MlName: "end_waits", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth: func(ts *vm.ThreadState, _ vm.Value, _ []vm.Value, _ *vm.TupleObject) vm.Value {
			if e.endWaits == nil {
				e.gate.endAsyncWaits()
				return vm.Py_None
			}
			saved := vm.PyEval_SaveThread(ts) // it writes to the host
			defer vm.PyEval_RestoreThread(saved)
			e.endWaits()
			return vm.Py_None
		},
	}, vm.NULL, vm.NULL)
	ns := t.NewDict()
	for name, value := range map[string]Object{
		"end_waits": t.wrap(endWaits),
		"__name__":  t.NewStr(awaitModule),
		"outside":   t.wrap(outside), "handles": t.wrap(handles), "waiting": t.wrap(waiting),
	} {
		if err := t.SetItem(ns, t.NewStr(name), value); err != nil {
			return err
		}
	}
	if _, err := t.Call(e.execFn, code, ns); err != nil {
		return err
	}
	e.awaitLoop, err = t.Item(ns, t.NewStr("Loop"))
	return err
}

// releaseLoop ends the event loop of the last Execute, if its own code did not
// come to that: a limit interrupted it, or a tool panicked.
func (e *Executor) releaseLoop(t *Thread) {
	if e.loop.valid() {
		t.CallMethod(e.loop, "release")
		e.loop = Object{}
	}
}

// ownException returns the exception of err, the error of code of the session, or
// nil.
func (e *Executor) ownException(err error) *Exception {
	var exc *Exception
	if !errors.As(err, &exc) || !exc.Object.valid() || exc.Object.owner != e.interp {
		return nil
	}
	return exc
}

// trimTraceback takes the frames that are not of the code out of the tracebacks
// of err: those of the coroutine functions of the tools, and, at the start,
// those of the event loop that awaitCode runs. It reports whether that of err has
// frames left.
func (e *Executor) trimTraceback(t *Thread, err error) bool {
	exc := e.ownException(err)
	if exc == nil || !vm.PyExceptionInstance_Check(exc.Object.value) {
		return true
	}
	return vm.PyException_TrimTraceback(t.ts, exc.Object.value, func(module string) bool {
		return e.loop.valid() && (module == awaitModule || module == "selectors" || strings.HasPrefix(module, "asyncio."))
	}, func(module string) bool { return module == "orochi._async" })
}

// describeWait trims the tracebacks of err. An interrupt that the code did not
// get, as it came in the event loop and the grace ended or the code had come to
// its end, has no frame then: it gets those of the code that waits.
func (e *Executor) describeWait(t *Thread, err error) {
	if err == nil || e.trimTraceback(t, err) || !e.loop.valid() {
		return
	}
	var interrupted *interruptedError
	if !errors.As(err, &interrupted) {
		return
	}
	if tb, err2 := t.CallMethod(e.loop, "stack"); err2 == nil && !tb.IsNone() {
		vm.PyException_SetTraceback(t.ts, e.ownException(err).Object.value, tb.value)
	}
}

// awaitHints are Result.Hint for the errors of asyncio that code which mixes a
// top-level await and an event loop of its own meets, by a part of their text.
var awaitHints = []struct{ text, hint string }{
	{"cannot be called from a running event loop", "Code with a top-level await runs in an event loop already: write await main() instead of asyncio.run(main())."},
	{"Cannot run the event loop while another loop is running", "Code with a top-level await runs in an event loop already: write await main() instead of an event loop of its own."},
	{"no running event loop", "Only code with a top-level await runs in an event loop: await the result here, as in await asyncio.gather(...)."},
	{"no current event loop", "Only code with a top-level await runs in an event loop: await the result here, as in await asyncio.gather(...)."},
	{"attached to a different loop", "Each run has an event loop of its own: make tasks, queues, locks and connections in the run that uses them."},
	{"is bound to a different event loop", "Each run has an event loop of its own: make tasks, queues, locks and connections in the run that uses them."},
	{"Event loop is closed", "Each run has an event loop of its own: make tasks, queues, locks and connections in the run that uses them."},
}

func awaitHint(info *ExceptionInfo) string {
	if info.Type == "RuntimeError" {
		for _, h := range awaitHints {
			if strings.Contains(info.Message, h.text) {
				return h.hint
			}
		}
	}
	return ""
}

// coroutineHint is Result.Hint for the value of a last expression that is a
// coroutine, or a list or tuple of them, which nothing has run.
func coroutineHint(value Object) string {
	if vm.PyCoro_CheckExact(value.value) {
		return "The value is a coroutine, which has not run: await it."
	}
	if vm.PyCoro_FirstIn(value.value) {
		return "The value holds coroutines, which have not run: await asyncio.gather(*...) runs them."
	}
	return ""
}

// asyncTool makes the coroutine function of a tool with Tool.Async. The call
// enters the gate when its coroutine starts, so that the calls keep the order in
// which the code made them, and waits there on the goroutine of its work.
func (e *Executor) asyncTool(tool *Tool) *HostFunction {
	return AsyncFunc(tool.Name, func(t *Thread, args Args) (AsyncWork, error) {
		x, argsJSON, err := e.admitCall(t, tool, args)
		if err != nil {
			return nil, err
		}
		// The context of the call is the Execute's, also in a thread of the code
		// that has an event loop of its own, and ends with the await too.
		ctx, cancel := context.WithCancel(x.ctx)
		var run func() (string, error)
		t.Detach(func() {
			more := t.more()
			run, more.onCancel, err = e.beginCall(x.ctx, ctx, more.loop, tool, argsJSON)
		})
		x.toolCallsMade.Add(1)
		if err != nil {
			cancel()
			return nil, e.callError(t, err)
		}
		return func(await context.Context) (result any, failure error) {
			defer cancel()
			defer context.AfterFunc(await, cancel)()
			defer func() {
				// The first panic goes on out of the Execute, which waits for no
				// other call then: that of another would end the process. An error
				// instead could reach the code before the first panic does, and end
				// it: nobody would wait for that panic then.
				if v := recover(); v != nil {
					if !x.panicked.Swap(true) {
						panicAgain(v)
					}
					<-ctx.Done()
					failure = errors.New("tool " + tool.Name + " panicked after another tool did")
				}
			}()
			out, err := run()
			return AsyncResult(func(t *Thread) (Object, error) { return e.toolResult(t, x, out, err) }), nil
		}, nil
	})
}

// panicAgain raises v again, which the calling deferred function has recovered. Its
// name tells internal/vm (panic_origin) that the frames of the first panic say whose it is.
func panicAgain(v any) { panic(v) }

// beginCall begins a call of tool, whose context is ctx, in the Execute whose
// context is execute and in the event loop with the number loop: it is in the queue
// of the gate when beginCall returns. run waits for its turn and runs it, and cancel
// is its vm.HostWork.Cancel.
func (e *Executor) beginCall(execute, ctx context.Context, loop int64, tool *Tool, args string) (run func() (string, error), cancel func() (passed func()), err error) {
	if tool.begin != nil {
		return tool.begin(execute, ctx, loop, args)
	}
	keys, err := toolKeys(tool, args)
	if err != nil {
		return nil, nil, err
	}
	of := gateLoop{n: loop}
	c := e.gate.enterFrom(tool, keys, ctx, of)
	return func() (string, error) { return e.gate.run(ctx, tool, c, args) }, func() func() {
		if !e.gate.cancel(c) {
			return nil
		}
		return func() { e.gate.passed(of) }
	}, nil
}
