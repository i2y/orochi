package progrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// counts are the counters of the packages of the programs, by index.
var counts = map[int]func() (entries, stops int64, runs map[string]int64){}

// Register is called by the main package that Run writes.
func Register(program int, f func() (entries, stops int64, runs map[string]int64)) {
	counts[program] = f
}

// Child is the main function of the binary that Run builds. Its arguments are
// the manifest, the index of the program to start with and the step to the
// next one; it prints a
// childResult on a line before and after each run.
func Child() {
	runtimefds.Free()
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	first, err := strconv.Atoi(os.Args[2])
	if err != nil {
		panic(err)
	}
	step, err := strconv.Atoi(os.Args[3])
	if err != nil {
		panic(err)
	}
	debug.SetGCPercent(400)
	vm.AOTKeep(true) // the runs make compiled code stop often
	vm.PyImport_AppendInittab("_disturb", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
			MName:    "_disturb",
			MMethods: []vm.PyMethodDef{{MlName: "interrupt", MlMeth: interrupt, MlFlags: vm.METH_FASTCALL}},
		})
	})
	go watchMemory()
	out := json.NewEncoder(os.Stdout)
	run := func(dir, name string, compiled bool) string {
		if m.Embed != "" {
			return embed(m.Embed, dir, name, m.Cache, compiled)
		}
		return runProgram(dir, name, m.Cache)
	}
	for i := first; i < len(m.Programs); i += step {
		c := childResult{Index: i, Phase: "interpreted"}
		out.Encode(c)
		c.Want = run(filepath.Join(m.Root, "aoti"), m.Programs[i], false)
		out.Encode(childResult{Index: i, Phase: "compiled"})
		for _, e := range m.Env {
			name, value, _ := strings.Cut(e, "=")
			os.Setenv(name, value)
		}
		c.Got = run(filepath.Join(m.Root, m.Second), m.Programs[i], true)
		for _, e := range m.Env {
			name, _, _ := strings.Cut(e, "=")
			os.Unsetenv(name)
		}
		if f := counts[i]; f != nil {
			c.Entries, c.Stops, c.Runs = f()
		}
		c.Phase = "done"
		out.Encode(c)
	}
}

// interrupt is _disturb.interrupt(signum, microseconds): after that time the
// interpreter gets the signal as from _thread.interrupt_main, which a thread
// of Python could call only when it has the GIL.
func interrupt(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if len(args) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "interrupt(signum, microseconds)")
		return vm.NULL
	}
	signum := vm.PyLong_AsLong(ts, args[0])
	delay := vm.PyLong_AsLong(ts, args[1])
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	interp := vm.PyThreadState_GetInterpreter(ts)
	time.AfterFunc(time.Duration(delay)*time.Microsecond, func() { vm.PyErr_SetInterruptEx(interp, int(signum)) })
	return vm.Py_None
}

// watchMemory ends the process when a program uses too much memory, before
// the machine suffers.
func watchMemory() {
	for {
		time.Sleep(20 * time.Millisecond)
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		if s.Sys-s.HeapReleased > 2<<30 {
			fmt.Fprintln(os.Stderr, "progrun: more than 2 GiB of memory")
			os.Exit(3)
		}
	}
}

// runProgram runs a program as orochi -s -S -B runs it.
func runProgram(dir, name, cache string) string {
	var stdout, stderr bytes.Buffer
	status := vm.Py_BytesMainWithEmbeddedStdlib([]string{"orochi", "-s", "-S", "-B", filepath.Join(dir, name+".py")}, strings.NewReader(""), &stdout, &stderr, stdlib.FS, cache)
	if runtime.GOOS != "windows" {
		status &= 0xff
	}
	return output(stdout.String(), stderr.String(), status, dir)
}
