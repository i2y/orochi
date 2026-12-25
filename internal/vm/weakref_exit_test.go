//go:build darwin || linux

package vm

import (
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// TestWeakrefFinalizeAtExit: while weakref.finalize goes through its objects at the
// exit, Go finds others dead: one with a __del__ that detaches a finalize object, and
// the referent of another one. Neither changes the dict that weakref goes through, and
// each function is called once.
func TestWeakrefFinalizeAtExit(t *testing.T) {
	setWeakrefWaitMax(t, time.Nanosecond)
	// What is dead is found in the middle of the exit function, not before.
	percent := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(percent)
	g := newGILTest(t)
	calls := map[string]int{}
	for _, name := range []string{"first", "dead", "detached", "last", "deleted"} {
		g.def(name, func(*ThreadState) Value { calls[name]++; return Py_None })
	}
	g.goCollects()
	g.must(`
import weakref
class O: pass
class D:
    def __init__(self): self.f = weakref.finalize(live, detached)
    def __del__(self): self.f.detach(); deleted()
class Info:
    # In the place of a finalize object: weakref asks it for this attribute.
    index = -1
    @property
    def atexit(self):
        if not calls:
            calls.append(collected())
            for _ in range(1000): pass
        return False
live, calls = O(), []
f1 = weakref.finalize(live, first)
weakref.finalize._registry["info"] = Info()
def drop(): D(); weakref.finalize(O(), dead)
drop()
f2 = weakref.finalize(live, last)
`)
	returns(t, func() { Py_FinalizeEx(g.ts) })
	if e := g.stderr.String(); e != "" {
		t.Errorf("stderr: %s", strings.TrimSpace(e))
	}
	for _, name := range []string{"first", "dead", "last", "deleted"} {
		if calls[name] != 1 {
			t.Errorf("%s was called %d times", name, calls[name])
		}
	}
	if calls["detached"] > 1 {
		t.Errorf("the detached function was called %d times", calls["detached"])
	}
}
