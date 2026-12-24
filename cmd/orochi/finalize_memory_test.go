//go:build unix

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/vm"
)

// The test binary, and so the programs that it runs, have a built-in module
// _unwinding, whose function runs says whether collections follow one another.
func init() {
	vm.PyImport_AppendInittab("_unwinding", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
			MName: "_unwinding",
			MMethods: []vm.PyMethodDef{{MlName: "runs", MlMeth: func(*vm.ThreadState, vm.Value, []vm.Value) vm.Value {
				return vm.PyBool_FromLong(vm.PyGC_Unwinding())
			}, MlFlags: vm.METH_FASTCALL}},
		})
	})
}

// standsStill is the environment of a program that stands still during a
// collection. It makes nothing new while collections follow one another either: how
// much garbage it makes meanwhile, which Go counts as live, depends on the machine.
const standsStill = "GODEBUG=gcstoptheworld=2"

// chainsProgram drops chains of argv[1] objects with a __del__ over a payload
// of 100,000 bytes, about 400 MB in a second, until it has made argv[2] of them
// or uses 1000 MB, and prints what it did.
const chainsProgram = `
import resource, sys, time, _unwinding
class Node:
    dels = 0
    def __init__(self, next): self.next = next
    def __del__(self): Node.dels += 1
def used():
    n = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    return n >> 20 if sys.platform == 'darwin' else n >> 10
levels, count = int(sys.argv[1]), int(sys.argv[2])
for i in range(count):
    x = bytearray(100_000)
    for _ in range(levels):
        x = Node(x)
    del x
    while _unwinding.runs():
        time.sleep(0.0001)
    if not i % 100 and used() > 1000:
        sys.exit(f'{used()} MB after {i} chains, {Node.dels} finalizers')
print('ok', Node.dels > 0)
`

// TestFinalizerChainsDoNotGrowTheHeap runs a program whose garbage is held by
// objects with finalizers. The heap multiplied with each collection of Go's
// when payload share * GOGC / 100 * levels was over 1: at the 500 of the
// command with one level, at Go's default of 100 with a few. (CPython uses 20
// MB.) The program makes 1500 MB of garbage, and used nearly all of it before the
// collections of finalize_unwind.go. The bound is not tight: at 500 a heap of 100 MB may grow
// to 600 before Go collects it.
func TestFinalizerChainsDoNotGrowTheHeap(t *testing.T) {
	for _, c := range []struct{ name, gogc, levels, count string }{
		{"command", "", "1", "15000"},
		{"command, 3 levels", "", "3", "15000"},
		{"GOGC=100, 6 levels", "GOGC=100", "6", "15000"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := cpytest.Child(t, os.Args[0], "-c", chainsProgram, c.levels, c.count)
			for _, v := range os.Environ() {
				if !strings.HasPrefix(v, "GOGC=") {
					cmd.Env = append(cmd.Env, v)
				}
			}
			cmd.Env = append(cmd.Env, "OROCHI_TEST_MAIN=1", standsStill)
			if c.gogc != "" {
				cmd.Env = append(cmd.Env, c.gogc)
			}
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != "ok True\n" {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

// TestFinalizersOfInterpretersDoNotGrowTheHeap: the same with interpreters that
// make their garbage at the same time, 1800 MB together, and used all of it before.
func TestFinalizersOfInterpretersDoNotGrowTheHeap(t *testing.T) {
	cmd := cpytest.Child(t, os.Args[0], "-c", `
import resource, sys, threading
from concurrent import interpreters
program = '''
import _imp, time
_imp._override_multi_interp_extensions_check(-1)
import _unwinding
class Node:
    def __init__(self, next): self.next = next
    def __del__(self): pass
for i in range(6000):
    Node(Node(bytearray(100_000)))
    while _unwinding.runs(): time.sleep(0.0001)
'''
interps = [interpreters.create() for _ in range(3)]
threads = [threading.Thread(target=i.exec, args=(program,)) for i in interps]
for t in threads: t.start()
for t in threads: t.join()
for i in interps: i.close()
n = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
n = n >> 20 if sys.platform == 'darwin' else n >> 10
print('ok' if n < 1000 else f'{n} MB')
`)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1", standsStill)
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok\n" {
		t.Errorf("%v\n%s", err, out)
	}
}
