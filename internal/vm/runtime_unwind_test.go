package vm

import (
	"runtime"
	"testing"
)

// TestUnwindMistake has a mistake of orochi's in the work that a panic of the host leaves:
// it ends the run, and the code of the host gets its own panic.
func TestUnwindMistake(t *testing.T) {
	ts := newGuardedThreadState(t)
	mine := &HostPanic{Value: "mine"}
	call := func(mistake bool) (r any) {
		PyThreadState_EnterHost(ts)
		defer PyThreadState_LeaveHost(ts)
		defer func() { r = recover() }()
		defer func() {
			r := recover()
			if mistake {
				ts.hostMarks[len(ts.hostMarks)-1].excInfo = nil
			}
			PyThreadState_PanicPasses(ts, r)
		}()
		PyThreadState_HostCalls(ts)
		panic(mine)
	}
	end := &ts.interp.runtime.end
	if r := call(false); r != mine || end.ended.Load() {
		t.Fatalf("panic %v, ended %v", r, end.ended.Load())
	}
	if r := call(true); r != mine {
		t.Errorf("the host gets %v", r)
	}
	if f := end.fault.Load(); !end.ended.Load() || f == nil {
		t.Errorf("ended %v, fault %v", end.ended.Load(), f)
	} else if _, ok := f.Value.(runtime.Error); !ok {
		t.Errorf("fault %v", f.Value)
	}
}
