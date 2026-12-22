package vm

import (
	"slices"
	"weak"
)

// The methods that frameless code calls.
//
// The closure of compiled code names the functions that it calls by a global
// name (aot_closure.go). A method is found through an object instead, and its
// class can come from any module. So a method is made ready when a site first
// meets it: the site asks for it (want) and has no answer yet, the interpreter
// makes this one call, and the next check of any closure, which is the entry
// into frameless code or comes before one, looks the names up that the method
// reads (AOTFunc.Closure), in the globals of its own function object. From then
// on the views of the sites name it, until something changes that a check looked
// at. Then the next check looks again.
//
// orochi: none of this is CPython's.

// aotMethod is a method that a site met.
type aotMethod struct {
	f       *AOTFunc
	fn      weak.Pointer[PyFunctionObject]
	changes uint8 // how often fn was another function object
}

// aotMethodChanges is how many function objects of one def statement are looked
// at: a class statement that runs again and again makes new ones each time,
// each of which would start an epoch.
const aotMethodChanges = 16

// methodReady reports whether frameless code may call f for fn now.
func (env *aotEnv) methodReady(f *AOTFunc, fn *PyFunctionObject) bool {
	if uint(f.slot) >= uint(len(env.funcs)) {
		return false
	}
	s := &env.funcs[f.slot]
	return s.fn == fn && s.ready == env.epoch
}

// want has the next check make f ready for its function object fn. It is not
// called for one that is ready.
func (env *aotEnv) want(f *AOTFunc, fn *PyFunctionObject) {
	i := slices.IndexFunc(env.methods, func(m aotMethod) bool { return m.f == f })
	if i < 0 {
		env.methods = append(env.methods, aotMethod{f: f, fn: weak.Make(fn)})
		env.changed()
		return
	}
	switch m := &env.methods[i]; {
	case m.fn == weak.Make(fn):
		if env.methodEpoch != env.epoch {
			return // the next check looks at it
		}
		// Its names do not hold what the code was made for.
	case m.changes < aotMethodChanges:
		m.fn = weak.Make(fn)
		m.changes++
		env.changed()
	}
}

// lookMethods looks up the names of the methods.
func (env *aotEnv) lookMethods(ts *ThreadState) {
	env.strict = true
	for i := range env.methods {
		m := &env.methods[i]
		fn := m.fn.Value()
		if fn == nil || fn.funcCode.coAOT != m.f || fn.funcGlobals == nil {
			continue
		}
		if m.f.Closure == nil {
			env.pass++
			env.files = append(env.files[:0], aotFileState{m.f.Path, fn.funcGlobals, fn.funcBuiltins})
		} else if !env.look(ts, m.f.Closure, fn.funcCode, fn.funcGlobals, fn.funcBuiltins) {
			continue
		}
		// The records of its calls are for fn, also when its closure names it.
		if s := &env.funcs[m.f.slot]; s.epoch == env.epoch && s.fn != fn {
			continue
		} else if s.pass != env.pass && !env.function(m.f, fn) {
			continue
		}
		env.funcs[m.f.slot].ready = env.epoch
	}
	env.strict = false
}

// AOTReady reports whether code with a frame may call the frameless code of f
// for the method v, which it has loaded before; see aotrt.Ready. The closure of
// the code was checked, and no Python code ran since.
func AOTReady(ts *ThreadState, v Value, f *AOTFunc) bool {
	return Py_IS_TYPE(v, &PyFunction_Type) && ts.aotEnv.methodReady(f, asFunction(v))
}

// AOTMakeReady is AOTCheckFrame for code that is about to call the method v as
// f, for which AOTReady is false or was not asked; see aotrt.MakeReady.
//
//go:noinline
func AOTMakeReady(ts *ThreadState, frame *AOTFrame, k *AOTClosure, v Value, f *AOTFunc) bool {
	if !Py_IS_TYPE(v, &PyFunction_Type) || asFunction(v).funcCode.coAOT != f {
		return false
	}
	env := aotEnvOf(ts)
	if fn := asFunction(v); !env.methodReady(f, fn) {
		env.want(f, fn)
	}
	return AOTCheckFrame(ts, frame, k) && AOTReady(ts, v, f)
}

// AOTMethodValue is the function object of the calls of f in frameless code,
// after a view named f or a check of a closure that names it.
func AOTMethodValue(ts *ThreadState, f *AOTFunc) Value {
	return valueOf(ts.aotEnv.funcs[f.slot].fn)
}
