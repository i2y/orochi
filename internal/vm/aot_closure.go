package vm

import (
	"math"
	"slices"
	"weak"
)

// The names that frameless compiled code depends on. Such code was made for
// what the globals, module attributes and builtins that it and the
// functions it calls read held when the program was compiled: the functions
// it calls directly, the builtins it computes, the constants it has as Go
// constants. No Python code runs while it runs, so they are checked where
// it is entered from code with a frame, all at once (AOTCheck): the closure
// of a compiled function is the list of them.
//
// A check looks the names up once and keeps the answer until something that
// it looked at changes (aotEnv.epoch): the dicts that it read are watched,
// name by name (typeDictOwner.watch), and so are the classes; the setters
// of a function's code and defaults and of a module's class tell as well.
// Nothing else pays for that: only the writes of a dict that is watched
// look at more than one word, and a store of an instruction into a global
// variable keeps its inline cache, unless compiled code depends on the
// value of the name.
//
// orochi: none of this is CPython's.

// AOTGlobalKind says what an AOTGlobal has to be.
type AOTGlobalKind uint8

// The kinds of AOTGlobal.
const (
	AOTGlobalFunc      AOTGlobalKind = iota + 1 // a function whose code is bound to Func
	AOTGlobalModule                             // a module (not an instance of a subclass)
	AOTGlobalClass                              // a class made by a class statement, whose metaclass changes no call and no attribute (plainMeta)
	AOTGlobalBuiltin                            // the builtin Builtin
	AOTGlobalMath                               // the function Math of the math module
	AOTGlobalInt                                // the int Int
	AOTGlobalFloat                              // the float Float, bit for bit
	AOTGlobalBool                               // True where Int is not 0, else False
	AOTGlobalStr                                // the str Str
	AOTGlobalNone                               // None
	AOTGlobalVar                                // any value: a variable
	AOTGlobalConst                              // item Index of co_consts of the code of Func
	AOTGlobalDefault                            // the default of parameter Index of the function Of
	AOTGlobalKwDefault                          // the item Name of __kwdefaults__ of the function Of
	aotGlobalKinds
)

// AOTGlobal is a name that frameless code reads; see aotrt.Global.
type AOTGlobal struct {
	Kind    AOTGlobalKind
	Path    string
	Of      *AOTGlobal
	Name    string
	Func    *AOTFunc
	Builtin AOTBuiltin
	Math    AOTMath
	Int     int64
	Float   float64
	Str     string
	Index   int

	slot int // its index in aotEnv.globals; 0 before AOTRegisterClosure
}

// AOTClosure is the list of the names that an entry of frameless code
// depends on; see aotrt.Closure.
type AOTClosure struct {
	Path    string
	Globals []*AOTGlobal

	slot int // its index in aotEnv.closures; 0 before AOTRegisterClosure
}

// AOTRegisterClosure registers k and its globals. The functions that they
// name are registered.
func AOTRegisterClosure(k *AOTClosure) {
	if k == nil || k.Path == "" {
		panic("orochi: AOTRegisterClosure of an incomplete AOTClosure")
	}
	aotRegistry.mu.Lock()
	defer aotRegistry.mu.Unlock()
	for _, g := range k.Globals {
		named := g.Kind != AOTGlobalConst && g.Kind != AOTGlobalDefault
		of := g.Kind == AOTGlobalDefault || g.Kind == AOTGlobalKwDefault
		if g.Kind < AOTGlobalFunc || g.Kind >= aotGlobalKinds || named && g.Name == "" ||
			(g.Kind == AOTGlobalFunc || g.Kind == AOTGlobalConst) && (g.Func == nil || g.Func.slot == 0) ||
			of && (g.Of == nil || g.Of.Kind != AOTGlobalFunc) ||
			!of && g.Of != nil && g.Of.Kind != AOTGlobalModule && g.Of.Kind != AOTGlobalClass ||
			g.Of != nil && g.Of.slot == 0 {
			panic("orochi: AOTRegisterClosure of an incomplete AOTGlobal " + g.Name)
		}
		if g.slot == 0 {
			aotRegistry.globals++
			g.slot = aotRegistry.globals
		}
	}
	if k.slot == 0 {
		aotRegistry.closures++
		k.slot = aotRegistry.closures
	}
}

// aotEnv is what the closures of compiled code have in one interpreter:
// what their checks found, and the number of the state that they saw. Only a
// thread that holds the GIL uses it.
type aotEnv struct {
	// epoch grows when something that a check looked at changes: what the
	// checks of an earlier epoch found does not count any more.
	epoch uint64
	// pass numbers the lookups of aotCheckSlow.
	pass uint64
	// The slot 0 of each is not used.
	closures []aotClosureState // by AOTClosure.slot
	globals  []aotGlobalState  // by AOTGlobal.slot
	funcs    []aotFuncState    // by AOTFunc.slot
	// files are the globals and builtins of the files that the running
	// check knows.
	files []aotFileState
	// views are what the sites know of objects, by AOTSite.slot (aot_attr.go),
	// and news what the calls of classes know, by AOTNewSite.slot. viewEpoch
	// is the epoch in which the views that name functions were made.
	views     []*AOTView
	news      []aotNewState
	viewEpoch uint64
	// methods are the methods that sites met, and methodEpoch is the epoch in
	// which their names were looked up (aot_method.go).
	methods     []aotMethod
	methodEpoch uint64
	// strict is set while names are looked up that no caller waits for: what
	// is not what an earlier look of the epoch found does not hold then, and
	// changes nothing.
	strict bool
	// moves are the dicts whose tables the running check has to move
	// (watch).
	moves []*DictObject
	// off are the ways into compiled code that are off, and timed is the number
	// of ways whose entries are timed now, for which meter runs; direct are those
	// of them that are calls by compiled code (aot_use.go).
	off []aotOff
	// folds are the generator expressions in place where the code stopped, by
	// AOTFold.slot, and foldsOff is the number of those that are off
	// (aot_fold.go).
	folds    []aotFoldState
	foldsOff int
	timed    int
	direct   []*aotUse
	meter    aotMeter
}

// aotClosureState is the last check of a closure: of the globals and builtins
// of a function or frame, and whether the names held what they have to.
type aotClosureState struct {
	epoch             uint64
	globals, builtins *DictObject
	ok                bool
}

// aotGlobalState is what the last check that looked for a name found: its
// value, or the entry of a variable.
type aotGlobalState struct {
	epoch uint64
	value Value
	entry *PyDictUnicodeEntry
	dict  *DictObject // the dict of entry
	// direct is set when a store may write entry (mayCacheStore).
	direct bool
	name   *StrObject
}

// aotFuncState is the function object that the last check found for a
// compiled function.
type aotFuncState struct {
	epoch, pass uint64
	fn          *PyFunctionObject
	ready       uint64 // the epoch in which fn may be called as a method
}

// aotFileState is the globals and builtins of the functions of a file.
type aotFileState struct {
	path              string
	globals, builtins *DictObject
}

// changed is called when something that a check looked at changes or may
// change.
func (env *aotEnv) changed() { env.epoch++ }

// drop lets go of all that the checks found, for a collection: C would not
// hold it. The next check of each closure looks again.
func (env *aotEnv) drop() {
	env.changed()
	clear(env.closures)
	for i := range env.globals {
		env.globals[i] = aotGlobalState{name: env.globals[i].name}
	}
	clear(env.funcs)
	clear(env.files)
	clear(env.news)
	env.dropViews(true)
	if env.foldsOff != 0 {
		env.retryFolds()
	}
	if len(env.off) != 0 {
		env.retry()
	}
}

// aotChanged is changed for what no watch sees: the code or the defaults of a
// function, or the class of a module or of a class, are set.
func aotChanged(ts *ThreadState) {
	if env := ts.interp.aotEnv; env != nil {
		env.changed()
	}
}

// AOTCheck reports whether the names of k hold what the compiled code was
// made for, in the globals of fn; see aotrt.Check.
func AOTCheck(ts *ThreadState, fn *PyFunctionObject, k *AOTClosure) bool {
	if env := ts.aotEnv; env != nil && uint(k.slot) < uint(len(env.closures)) {
		s := &env.closures[k.slot]
		if s.epoch == env.epoch && s.globals == fn.funcGlobals && s.builtins == fn.funcBuiltins {
			return s.ok
		}
	}
	return aotCheckSlow(ts, k, fn.funcCode, fn.funcGlobals, fn.funcBuiltins)
}

// AOTCheckFrame is AOTCheck for code that runs in frame. A frame whose names
// are looked up in locals of its own first (a class body, code run by exec
// with two dicts) does not pass.
func AOTCheckFrame(ts *ThreadState, frame *AOTFrame, k *AOTClosure) bool {
	if frame.fGlobals == nil || frame.fLocals != nil && frame.fLocals != &frame.fGlobals.Object {
		return false
	}
	if env := ts.aotEnv; env != nil && uint(k.slot) < uint(len(env.closures)) {
		s := &env.closures[k.slot]
		if s.epoch == env.epoch && s.globals == frame.fGlobals && s.builtins == frame.fBuiltins {
			return s.ok
		}
	}
	return aotCheckSlow(ts, k, cast[PyCodeObject](frame.fExecutable), frame.fGlobals, frame.fBuiltins)
}

// aotCheckSlow looks the names of k up, for code whose globals and builtins
// are given.
//
//go:noinline
func aotCheckSlow(ts *ThreadState, k *AOTClosure, code *PyCodeObject, globals, builtins *DictObject) bool {
	env := aotEnvOf(ts)
	if k.slot == 0 {
		return false // not registered
	}
	env.grow()
	s := &env.closures[k.slot]
	// The first look at a name watches it, which can move the table of its
	// dict, and an object that a check of another closure relies on can turn
	// out to be another one: then the epoch changes, and the next look finds
	// everything in place.
	for range 8 {
		epoch := env.epoch
		ok := env.look(ts, k, code, globals, builtins)
		if env.epoch == epoch && env.methodEpoch != epoch {
			env.lookMethods(ts)
			env.methodEpoch = epoch
		}
		for _, mp := range env.moves {
			dictLazyStoreInvalidate(mp)
		}
		clear(env.moves)
		env.moves = env.moves[:0]
		clear(env.files)
		if env.epoch == epoch {
			if env.viewEpoch != epoch {
				env.dropViews(false)
				env.viewEpoch = epoch
			}
			*s = aotClosureState{epoch: epoch, globals: globals, builtins: builtins, ok: ok}
			return ok
		}
	}
	return false
}

// aotEnvOf returns the aotEnv of the interpreter of ts.
func aotEnvOf(ts *ThreadState) *aotEnv {
	if ts.aotEnv == nil {
		if ts.interp.aotEnv == nil {
			ts.interp.aotEnv = &aotEnv{epoch: 1}
		}
		ts.aotEnv = ts.interp.aotEnv
	}
	return ts.aotEnv
}

// grow makes room for what was registered since the last check.
func (env *aotEnv) grow() {
	aotRegistry.mu.RLock()
	closures, globals, funcs := aotRegistry.closures, aotRegistry.globals, aotRegistry.slots
	aotRegistry.mu.RUnlock()
	env.closures = growTo(env.closures, closures+1)
	env.globals = growTo(env.globals, globals+1)
	env.funcs = growTo(env.funcs, funcs+1)
}

// growTo returns s with zero values appended up to the length n.
func growTo[T any](s []T, n int) []T {
	if len(s) >= n {
		return s
	}
	return append(s, make([]T, n-len(s))...)
}

// look looks every name of k up and reports whether all hold what they have
// to. It runs no Python code.
func (env *aotEnv) look(ts *ThreadState, k *AOTClosure, code *PyCodeObject, globals, builtins *DictObject) bool {
	env.pass++
	env.files = append(env.files[:0], aotFileState{k.Path, globals, builtins})
	for _, g := range k.Globals {
		v, entry, mp := env.find(ts, g, code)
		if v.IsNULL() || !env.holds(ts, g, v) {
			return false
		}
		s := &env.globals[g.slot]
		if s.epoch == env.epoch && (s.entry != entry || entry == nil && !Is(s.value, v)) {
			// Another check of this epoch found something else: the module
			// is loaded twice.
			if env.strict {
				return false
			}
			env.changed()
		}
		s.epoch, s.value, s.entry, s.dict = env.epoch, v, entry, mp
		s.direct = entry != nil && mp.maOwner.mayCacheStore(s.name.value())
	}
	return true
}

// file returns the globals and builtins of the functions of the file path,
// or nil.
func (env *aotEnv) file(path string) *aotFileState {
	for i := range env.files {
		if env.files[i].path == path {
			return &env.files[i]
		}
	}
	return nil
}

// find returns the value of g now, and of a variable also its entry and the
// dict of the entry. It returns NULL when there is none, or none that can be
// looked up and watched without running Python code.
func (env *aotEnv) find(ts *ThreadState, g *AOTGlobal, code *PyCodeObject) (v Value, entry *PyDictUnicodeEntry, mp *DictObject) {
	switch g.Kind {
	case AOTGlobalConst:
		if code.coAOT != g.Func {
			s := &env.funcs[g.Func.slot]
			if s.pass != env.pass {
				return NULL, nil, nil
			}
			code = s.fn.funcCode
		}
		if consts := code.coConsts.ObItem; g.Index >= 0 && g.Index < len(consts) {
			return consts[g.Index], nil, nil
		}
		return NULL, nil, nil
	case AOTGlobalDefault:
		return AOTDefault(asFunction(env.globals[g.Of.slot].value), g.Index), nil, nil
	}
	how := aotWatchValue
	if g.Kind == AOTGlobalVar {
		how = aotWatchEntry
	}
	name := env.globals[g.slot].name
	if name == nil {
		name = PyUnicode_InternFromString(ts, g.Name)
		env.globals[g.slot].name = name
	}
	switch {
	case g.Of == nil:
		file := env.file(g.Path)
		if file == nil {
			return NULL, nil, nil
		}
		mp = file.globals
		var ok bool
		if entry, ok = env.entry(ts, mp, name, how); !ok {
			return NULL, nil, nil
		}
		if entry == nil && g.Kind != AOTGlobalVar {
			mp = file.builtins
			entry, _ = env.entry(ts, mp, name, how)
		}
	case g.Kind == AOTGlobalKwDefault:
		mp = asFunction(env.globals[g.Of.slot].value).funcKwdefaults
		entry, _ = env.entry(ts, mp, name, how)
	case g.Of.Kind == AOTGlobalModule:
		if !_PyType_Lookup(ts, &PyModule_Type, name).IsNULL() {
			return NULL, nil, nil // __dict__, which the dict of the module does not hide
		}
		mp = asModule(env.globals[g.Of.slot].value).mdDict
		entry, _ = env.entry(ts, mp, name, how)
	default: // AOTGlobalClass
		// Any change of the attributes of a watched class starts an epoch. So
		// one that no name is looked up in is not watched.
		t := asType(env.globals[g.Of.slot].value)
		if !assign_version_tag(ts, t) {
			return NULL, nil, nil
		}
		t.aotWatch = env
		return env.classAttr(ts, t, name), nil, nil
	}
	if entry == nil {
		return NULL, nil, nil
	}
	if PyLazyImport_CheckExact(entry.meValue) {
		// The interpreter's load of the name replaces it.
		env.watch(mp, name, aotWatchValue)
		return NULL, nil, nil
	}
	if g.Kind != AOTGlobalVar {
		return entry.meValue, nil, nil
	}
	// A lazy import object that replaces the value moves the table.
	dictWatchLazy(mp)
	return entry.meValue, entry, mp
}

// entry returns the entry of name in mp, or nil when mp has none, and
// watches the name. ok is false when the lookup could run Python code: mp is
// no exact dict, or has keys that are not str.
func (env *aotEnv) entry(ts *ThreadState, mp *DictObject, name *StrObject, how uint8) (entry *PyDictUnicodeEntry, ok bool) {
	if mp == nil || !PyDict_CheckExact(mp.value()) || !DK_IS_UNICODE(mp.maKeys) {
		return nil, false
	}
	env.watch(mp, name, how)
	entry, _ = dictEntryForStr(ts, mp, name.value())
	return entry, true
}

// classAttr returns what the load of the attribute name of the class t, whose
// metaclass is a plain one, gives. It returns NULL for a data descriptor of the
// metaclass (__name__), which hides the attribute of the class, and for one whose
// load can run Python code or makes a new object (__get__).
func (env *aotEnv) classAttr(ts *ThreadState, t *TypeObject, name *StrObject) Value {
	for _, b := range t.TpMro.ObItem {
		if d := lookup_tp_dict(ts, asType(b)); d == nil || !DK_IS_UNICODE(d.maKeys) {
			return NULL
		}
	}
	if meta := _PyType_Lookup(ts, t.ObType, name); !meta.IsNULL() && Py_TYPE(meta).TpDescrSet != nil {
		return NULL
	}
	v := _PyType_Lookup(ts, t, name)
	switch {
	case v.IsNULL(), Py_TYPE(v).TpDescrGet == nil, Py_IS_TYPE(v, &PyFunction_Type), Py_IS_TYPE(v, &PyProperty_Type):
		return v
	case Py_IS_TYPE(v, &PyStaticMethod_Type):
		return _PyStaticMethod_GetFunc(v)
	}
	return NULL
}

// plainMeta reports whether the classes whose metaclass is meta are called, and
// have their attributes looked up, as those of type: ABCMeta is such a one, and
// the metaclass of the enumerations is not. A change of it starts an epoch.
func (env *aotEnv) plainMeta(ts *ThreadState, meta *TypeObject) bool {
	if meta == &PyType_Type {
		return true
	}
	if !isFunc(meta.TpCall, type_tp_call) || !isFunc(meta.TpGetattro, type_getattro) || !isFunc(meta.TpSetattro, type_setattro) ||
		!aotPlainNames(ts, meta) || !assign_version_tag(ts, meta) {
		return false
	}
	meta.aotWatch = env
	return true
}

// holds reports whether v is what g has to be.
func (env *aotEnv) holds(ts *ThreadState, g *AOTGlobal, v Value) bool {
	switch g.Kind {
	case AOTGlobalFunc:
		return PyFunction_Check(v) && env.function(g.Func, asFunction(v))
	case AOTGlobalModule:
		return PyModule_CheckExact(v)
	case AOTGlobalClass:
		if !PyType_Check(v) || !env.plainMeta(ts, v.O.ObType) {
			return false
		}
		t := asType(v)
		return t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 && t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0
	case AOTGlobalBuiltin:
		return AOTIsBuiltin(v, g.Builtin)
	case AOTGlobalMath:
		return AOTIsMath(v, g.Math)
	case AOTGlobalInt:
		return v.isSmallInt() && v.smallInt() == g.Int
	case AOTGlobalFloat:
		return v.isInlineFloat() && math.Float64bits(v.inlineFloat()) == math.Float64bits(g.Float)
	case AOTGlobalBool:
		return Is(v, PyBool_FromLong(g.Int != 0))
	case AOTGlobalStr:
		return PyUnicode_CheckExact(v) && PyUnicode_AsUTF8(asStr(v)) == g.Str
	case AOTGlobalNone:
		return Is(v, Py_None)
	}
	return true // AOTGlobalVar, AOTGlobalConst, AOTGlobalDefault, AOTGlobalKwDefault
}

// function reports whether fn is a function of the code of f whose globals
// and builtins are those of the other functions of its file, and whose
// frameless code may be called, and makes it the function that the records of f
// are for.
func (env *aotEnv) function(f *AOTFunc, fn *PyFunctionObject) bool {
	if fn.funcCode.coAOT != f || aotDirectOff(fn.funcCode) {
		return false
	}
	if file := env.file(f.Path); file == nil {
		env.files = append(env.files, aotFileState{f.Path, fn.funcGlobals, fn.funcBuiltins})
	} else if file.globals != fn.funcGlobals || file.builtins != fn.funcBuiltins {
		return false
	}
	s := &env.funcs[f.slot]
	if s.fn != fn {
		if s.pass == env.pass {
			return false // two functions made of one def statement
		}
		if s.epoch == env.epoch {
			if env.strict {
				return false
			}
			env.changed()
		}
	}
	s.epoch, s.pass, s.fn = env.epoch, env.pass, fn
	return true
}

// The ways in which a name of a dict is watched.
const (
	aotWatchEntry uint8 = iota + 1 // whether the dict has the name, and its entry
	aotWatchValue                  // also its value
)

// aotDictWatch is the names of a dict that the checks of compiled code looked
// at.
type aotDictWatch struct {
	env   *aotEnv
	names map[string]uint8
}

// watch watches name in mp, an exact dict.
func (env *aotEnv) watch(mp *DictObject, name *StrObject, how uint8) {
	o := mp.maOwner
	if o == nil {
		o = &typeDictOwner{}
		mp.maOwner = o
	}
	w := o.watch
	if w == nil {
		w = &aotDictWatch{env: env, names: make(map[string]uint8)}
		o.watch = w
	}
	key := PyUnicode_AsUTF8(name)
	if w.names[key] >= how {
		return
	}
	w.names[key] = how
	if how == aotWatchValue && !slices.Contains(env.moves, mp) {
		// The cache of a store instruction can hold the entry of the name and
		// write it without a word: a new table makes it miss, and it is not
		// filled again for this name (mayCacheStore).
		env.moves = append(env.moves, mp)
	}
}

// concerns reports whether a change of the value of key from old to value
// (NULL: none) changes something that is watched.
func (w *aotDictWatch) concerns(key, old, value Value) bool {
	if !PyUnicode_CheckExact(key) {
		return true
	}
	switch w.names[PyUnicode_AsUTF8(asStr(key))] {
	case aotWatchValue:
		return !Is(old, value)
	case aotWatchEntry:
		return old.IsNULL() || value.IsNULL()
	}
	return false
}

// mayCacheStore reports whether the cache of a store instruction may hold the
// entry of name, a str, in the dict of o, and write it without
// typeDictWrite.
func (o *typeDictOwner) mayCacheStore(name Value) bool {
	return o.kept == nil && o.heap == (weak.Pointer[TypeObject]{}) && o.watch != nil &&
		o.watch.names[PyUnicode_AsUTF8(asStr(name))] != aotWatchValue
}

// AOTGlobalValue is the value of g now, after a check of a closure of g.
func AOTGlobalValue(ts *ThreadState, g *AOTGlobal) Value {
	s := &ts.aotEnv.globals[g.slot]
	if s.entry != nil {
		return s.entry.meValue
	}
	return s.value
}

// AOTSetGlobalValue stores v in the variable g, after a check of a closure
// of g.
func AOTSetGlobalValue(ts *ThreadState, g *AOTGlobal, v Value) {
	s := &ts.aotEnv.globals[g.slot]
	if s.direct && v.O.ObType != &PyLazyImport_Type {
		s.entry.meValue = v
		return
	}
	// The store of an existing str key does not fail and runs no Python code.
	PyDict_SetItem(ts, s.dict.value(), s.name.value(), v)
}

// AOTFreeVar is the contents of free variable i of fn, or NULL when its cell
// is empty.
func AOTFreeVar(fn *PyFunctionObject, i int) Value {
	return PyCell_GetRef(asCell(fn.funcClosure.ObItem[i]))
}
