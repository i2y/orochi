package orochi

import (
	"context"
	"fmt"
	"time"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	hostapi.Extensions = extensions
	hostapi.New = func(config *vm.PyConfig) (any, error) { return newFromConfig(config) }
	hostapi.RunMain = func(interp any, ctx context.Context, grace time.Duration, fn func(ts *vm.ThreadState) error) error {
		err, _ := interp.(*Interpreter).runMain(ctx, cancelGrace(grace), 0, false, func(t *Thread) error { return fn(t.ts) })
		return err
	}
	hostapi.Close = func(interp any, ctx context.Context, grace time.Duration) error {
		return interp.(*Interpreter).closeContext(ctx, cancelGrace(grace))
	}
}

// attachedSlot holds the Interpreter of the host functions of an interpreter
// that package orochi did not open (attached).
var attachedSlot = vm.NewInterpSlot[Interpreter]()

// extensions is hostapi.Extensions.
func extensions(named []hostapi.Module) ([]vm.BuiltinModule, error) {
	modules := make([]*Module, len(named))
	for k, n := range named {
		m, ok := n.(*Module)
		if !ok {
			return nil, fmt.Errorf("orochi: extension module of the type %T, not *orochi.Module", n)
		}
		modules[k] = m
	}
	if err := validateModules(modules); err != nil {
		return nil, err
	}
	table := make([]vm.BuiltinModule, len(modules))
	for k, m := range modules {
		table[k] = vm.BuiltinModule{Name: m.name, Packages: m.files, Init: func(ts *vm.ThreadState) vm.Value {
			i, err := attached(ts, modules)
			if err != nil {
				vm.PyErr_SetString(ts, vm.PyExc_ImportError, fmt.Sprintf("extension module %s: %v", m.name, err))
				return vm.NULL
			}
			return i.initHostModule(ts, m)
		}}
	}
	return table, nil
}

// attached returns the Interpreter that the Threads of host functions have in
// the interpreter of ts, which package orochi did not open. It makes it for the
// first module of modules that the interpreter imports. The Interpreter is the
// owner of the Objects of these Threads and has the types of their errors. No
// host gets it, so nothing runs in it or closes it.
func attached(ts *vm.ThreadState, modules []*Module) (*Interpreter, error) {
	if i := attachedSlot.Get(ts); i != nil {
		return i, nil
	}
	i := &Interpreter{
		vmInterp:     vm.PyThreadState_GetInterpreter(ts),
		mainTS:       ts,
		active:       make(map[uint64]*Thread),
		modules:      modules,
		cancelGrace:  cancelGrace(0),
		epilogueTime: epilogueTime,
	}
	if err := i.cacheBuiltinTypes(); err != nil {
		return nil, err
	}
	// The import of builtins can run code of the program, and so another
	// thread that imports a module: every Thread has the same Interpreter.
	if first := attachedSlot.Get(ts); first != nil {
		return first, nil
	}
	attachedSlot.Set(ts, i)
	return i, nil
}
