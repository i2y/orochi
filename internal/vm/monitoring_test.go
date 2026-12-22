package vm

import "testing"

// A callback of EXCEPTION_HANDLED that raises unwinds from the start of the
// handler, whose clean-up then restores the handled exception that the
// handler did not save: orochi restored what an unset register held, so
// that sys.exc_info() returned some other object, and the next exception
// that had it as its context crashed the interpreter.
func TestMonitoringExceptionHandledCallbackRaises(t *testing.T) {
	checkSameAsCPython(t, `
import sys

EVENT = sys.monitoring.events.EXCEPTION_HANDLED
sys.monitoring.use_tool_id(3, "test")

class Callback:
    def __init__(self):
        self.raised = False
    def __call__(self, *args):
        if not self.raised:
            self.raised = True
            raise OSError(42)

class CM:
    def __enter__(self):
        pass
    def __exit__(self, *args):
        print("exit", args[0], sys.exc_info()[0])

def not_matched():
    a = "local"
    try:
        raise KeyError(1)
    except ValueError as e:
        print("not here")

def matched():
    a = "local"
    try:
        raise KeyError(1)
    except KeyError as e:
        print("not here")

def in_with():
    a = "local"
    with CM():
        if a:
            raise KeyError(1)

def in_handler():
    try:
        raise TypeError(2)
    except TypeError:
        try:
            matched()
        finally:
            print("finally", sys.exc_info()[1])

def stop():
    try:
        next(iter([]))
    except StopIteration as e:
        print("stop", repr(e.__context__))

for f in not_matched, matched, in_with, in_handler:
    print(f.__name__)
    sys.monitoring.register_callback(3, EVENT, Callback())
    sys.monitoring.set_events(3, EVENT)
    try:
        f()
    except BaseException as e:
        sys.monitoring.set_events(3, 0)
        print(repr(e))
    sys.monitoring.set_events(3, 0)
    print(sys.exc_info())
    stop()
`)
}

// A thread that ends with a trace and a profile function is not counted any
// more: once the other threads have none, no code stops for their events.
func TestTraceFunctionsOfEndedThreads(t *testing.T) {
	ts := newInitializedThreadState(t)
	if PyRun_SimpleStringFlags(ts, []byte(`
import sys, _thread
def target():
    sys.settrace(lambda *args: None)
    sys.setprofile(lambda *args: None)
handles = [_thread.start_joinable_thread(target) for _ in range(3)]
for h in handles: h.join()
sys.settrace(None)
sys.setprofile(None)
`), nil) != 0 {
		t.Fatal("the program failed")
	}
	if tracing, profiling := ts.interp.sysTracingThreads, ts.interp.sysProfilingThreads; tracing != 0 || profiling != 0 {
		t.Errorf("%d threads trace and %d profile after they ended", tracing, profiling)
	}
	if ts.monitoringActive {
		t.Error("the code still stops for monitoring events")
	}
}
