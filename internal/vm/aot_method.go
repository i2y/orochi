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
	if !Py_IS_TYPE(v, &PyFunction_Type) || asFunction(v).funcCode.coAOT != f || aotDirectOff(asFunction(v).funcCode) {
		return false
	}
	env := aotEnvOf(ts)
	if fn := asFunction(v); !env.methodReady(f, fn) {
		env.want(f, fn)
	}
	return AOTCheckFrame(ts, frame, k) && AOTReady(ts, v, f)
}

// AOTCheckMethod is AOTCheck for the entry of f, called for its function object
// fn, which super() in its code needs; see aotrt.CheckMethod.
func AOTCheckMethod(ts *ThreadState, fn *PyFunctionObject, k *AOTClosure, f *AOTFunc) bool {
	return AOTCheck(ts, fn, k) && ts.aotEnv.methodReady(f, fn) || aotMakeMethod(ts, fn, k, f)
}

//go:noinline
func aotMakeMethod(ts *ThreadState, fn *PyFunctionObject, k *AOTClosure, f *AOTFunc) bool {
	env := aotEnvOf(ts)
	env.want(f, fn)
	return AOTCheck(ts, fn, k) && env.methodReady(f, fn)
}

// AOTFuncValue is the function fn as an object.
func AOTFuncValue(fn *PyFunctionObject) Value { return valueOf(fn) }

// AOTMethodValue is the function object of the calls of f in frameless code,
// after a view named f or a check of a closure that names it.
func AOTMethodValue(ts *ThreadState, f *AOTFunc) Value {
	return valueOf(ts.aotEnv.funcs[f.slot].fn)
}

// AOTMethodFunc is AOTMethodValue as a function.
func AOTMethodFunc(ts *ThreadState, f *AOTFunc) *PyFunctionObject {
	return ts.aotEnv.funcs[f.slot].fn
}

// aotEnterInit is the entry of compiled code (aotEnterGeneric, aotEnterBound)
// for the CALL at pc of a class whose __init__ is fn. The first of args is the
// new object, which is the result.
func aotEnterInit(ts *ThreadState, frame *_PyInterpreterFrame, pc int, fn *PyFunctionObject, args []Value, kwnames *TupleObject) (res Value, entered bool) {
	obj := args[0]
	if code := fn.funcCode; kwnames != nil || len(args) != code.coArgcount || !code.coSimpleCall {
		res, entered = aotEnterBound(ts, frame, pc, fn, args, kwnames)
	} else {
		res, entered = aotEnterGeneric(ts, frame, pc, fn, args)
	}
	return aotInitResult(ts, obj, res), entered
}

// AOTSuperInit returns what super().__init__ is in the compiled method f, whose
// first argument self is, when a call of it only keeps the arguments, as
// BaseException.__init__ does (AOTInitException); else NULL. See aotrt.SuperInit.
func AOTSuperInit(ts *ThreadState, f *AOTFunc, self Value) Value {
	cell := aotEnvOf(ts).superCell(f)
	if cell == nil {
		return NULL
	}
	cls, tp := cell.obRef, Py_TYPE(self)
	if cls.IsNULL() || !PyType_Check(cls) || !PyType_IsSubtype(tp, asType(cls)) || !aotPlainNames(ts, tp) {
		return NULL
	}
	init := _super_lookup_descr(ts, asType(cls), tp, _Py_ID.__init__.value())
	if init.IsNULL() || !Py_IS_TYPE(init, &PyWrapperDescr_Type) {
		return NULL
	}
	d := cast[PyWrapperDescrObject](init.O)
	if d.dWrapped != funcPtr(BaseException_init) || !PyType_IsSubtype(tp, d.dType) || !PyType_IsSubtype(tp, PyExc_BaseException) {
		return NULL
	}
	return init
}

// AOTInitException is the call of what AOTSuperInit returned for self with args.
func AOTInitException(self Value, args ...Value) {
	asBaseException(self).args = _PyTuple_FromArray(args)
}
