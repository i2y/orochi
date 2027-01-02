package orochi

import (
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// Members are the initial attributes of a host module. Values may be
// *HostFunction values made by Func, FuncOf, AsyncFunc or AsyncFuncOf, *Class
// values made by NewClass (the module then has the class's type), Objects of the module's
// interpreter, or Go values that Thread.FromGo converts. NewModule copies
// the map.
type Members map[string]any

// Module describes a host module. Modules in Options.Modules import like
// built-in modules: each interpreter makes its own module object when the
// module is first imported.
type Module struct {
	name    string
	members Members
	files   *vm.PackageSet // of WithFiles, or nil
}

// NewModule describes a host module named name with members. The module is
// materialized when an interpreter configured with it first imports it.
func NewModule(name string, members Members) *Module {
	copied := make(Members, len(members))
	for name, value := range members {
		copied[name] = value
	}
	return &Module{name: name, members: copied}
}

// Name returns the module's import name.
func (m *Module) Name() string {
	if m == nil {
		return ""
	}
	return m.name
}

// WithFiles returns a module like m that comes with Python files, for an extension
// that is a Python package with a part in Go, such as fastgeo with the module
// fastgeo._native:
//
//	//go:embed all:python
//	var files embed.FS
//
//	var Module = orochi.NewModule("fastgeo._native", orochi.Members{...}).WithFiles(files, "python")
//
// The directory dir of files holds what site-packages would: the folder fastgeo with
// its __init__.py, other packages and modules (.py), and, for importlib.metadata,
// fastgeo-1.2.0.dist-info with the file METADATA. Every interpreter that has the
// module can import them, a sandboxed one too, which reads no file of the system for
// it. The files of a package that is found on sys.path are used instead of these.
//
// The pattern of go:embed needs all:, as it leaves out the names that begin with _
// otherwise, and so __init__.py.
//
// WithFiles panics when m has files already, when dir has no package, when a folder
// with the name of a package has no __init__.py, and when a package has the name of
// the module, which would hide it. New fails for two modules
// with one package, and for a package with the name of a module of the standard
// library.
func (m *Module) WithFiles(files fs.FS, dir string) *Module {
	invalid := func(format string, args ...any) {
		panic(fmt.Sprintf("orochi: WithFiles of the module %s: ", m.name) + fmt.Sprintf(format, args...))
	}
	if m.files != nil {
		invalid("it has files already")
	}
	sub, err := fs.Sub(files, path.Clean(dir))
	if err != nil {
		invalid("%v", err)
	}
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		invalid("%v", err)
	}
	const hint = "a pattern of go:embed leaves out the names that begin with _ unless it begins with all:"
	var names []string
	for _, entry := range entries {
		name, isFile := entry.Name(), !entry.IsDir()
		if isFile {
			var ok bool
			if name, ok = strings.CutSuffix(name, ".py"); !ok {
				continue
			}
		}
		if !isIdentifier(name) || name == "__pycache__" {
			continue
		}
		if !isFile {
			if _, err := fs.Stat(sub, name+"/__init__.py"); err != nil {
				invalid("the folder %s has no __init__.py: %s", name, hint)
			}
		}
		if name == m.name {
			invalid("the package %s has the name of the module: give the module another one, such as %s._native", name, name)
		}
		if slices.Contains(names, name) {
			invalid("%s is both a package and a module", name)
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		invalid("%s has no Python package: %s", dir, hint)
	}
	with := *m
	with.files = &vm.PackageSet{Dir: "orochi-" + names[0], Files: sub, Names: names}
	return &with
}

// Packages returns the names of the top-level packages and modules in the files of
// WithFiles, which Python code imports, sorted. It returns nil for a module without
// files.
func (m *Module) Packages() []string {
	if m == nil || m.files == nil {
		return nil
	}
	return slices.Clone(m.files.Names)
}

func validateModules(modules []*Module) error {
	seen := make(map[string]bool, len(modules))
	packages := map[string]string{}
	for _, m := range modules {
		if m == nil {
			return fmt.Errorf("orochi: nil host module")
		}
		if m.name == "" {
			return fmt.Errorf("orochi: host module name is empty")
		}
		if seen[m.name] {
			return fmt.Errorf("orochi: host module %q is registered twice", m.name)
		}
		seen[m.name] = true
		if vm.PyImport_InittabHas(m.name) {
			return fmt.Errorf("orochi: host module %q conflicts with a built-in module", m.name)
		}
		for _, name := range m.Packages() {
			if other, ok := packages[name]; ok {
				return fmt.Errorf("orochi: the package %q comes with two host modules, %q and %q", name, other, m.name)
			}
			packages[name] = m.name
			if vm.PyImport_IsPackageOfProgram(name) || vm.PyImport_InittabHas(name) {
				return fmt.Errorf("orochi: the package %q of the host module %q has the name of a module that is part of orochi", name, m.name)
			}
		}
	}
	for name, m := range packages {
		if seen[name] {
			return fmt.Errorf("orochi: the package %q of the host module %q has the name of another host module", name, m)
		}
	}
	return nil
}

func (i *Interpreter) initHostModule(ts *vm.ThreadState, mod *Module) vm.Value {
	def := &vm.PyModuleDef{MName: mod.name}
	def.MExec = func(execTS *vm.ThreadState, module vm.Value) int {
		thread := &Thread{interp: i, ts: execTS}
		thread.enter()
		defer thread.leave()

		keys := make([]string, 0, len(mod.members))
		for name := range mod.members {
			keys = append(keys, name)
		}
		sort.Strings(keys)
		for _, name := range keys {
			value, err := thread.memberValue(mod.members[name], module)
			if err != nil {
				thread.setException(i.typeError, fmt.Sprintf("host module %s member %s: %v", mod.name, name, err))
				return -1
			}
			if vm.PyObject_SetAttrString(execTS, module, name, value) < 0 {
				return -1
			}
		}
		return 0
	}
	return vm.PyModule_FromDef(ts, def)
}

func (t *Thread) memberValue(x any, module vm.Value) (vm.Value, error) {
	if fn, ok := x.(*HostFunction); ok {
		if fn == nil {
			return vm.NULL, fmt.Errorf("nil host function")
		}
		var v vm.Value
		if fn.start != nil {
			v = t.interp.makeAsyncFunction(t.ts, &asyncFunction{
				name: fn.name, qualname: fn.name, module: moduleNameOf(t.ts, module), doc: fn.doc, params: fn.params,
				what: "host function " + fn.name, start: fn.start, raise: fn.raise,
			})
		} else {
			v = t.interp.makeHostFunction(t.ts, module, fn)
		}
		if v.IsNULL() {
			return vm.NULL, t.pyError()
		}
		return v, nil
	}
	if cls, ok := x.(classMember); ok {
		return cls.memberType(t)
	}
	obj, err := t.FromGo(x)
	if err != nil {
		return vm.NULL, err
	}
	return obj.value, nil
}

// HostFunction is a Go function exposed to Python: as a
// builtin_function_or_method when it is made by Func or FuncOf, and as a
// coroutine function when it is made by AsyncFunc or AsyncFuncOf.
type HostFunction struct {
	name string
	fn   func(*Thread, Args) (Object, error)
	// doc is the function's __doc__, or "" for the default.
	doc string
	// start is set, instead of fn, for a coroutine function, and raise raises
	// its errors, as asyncFunction says.
	start func(*Thread, Args) (AsyncWork, error)
	raise func(*Thread, error)
	// params are the declared parameters (Signature), or nil, and reflected is
	// the Go function of FuncOf and AsyncFuncOf, or nil.
	params    *vm.HostParams
	reflected *reflectedFunc
}

// Func makes a Python builtin function named name from fn. fn receives the
// Thread of the Python call; it must use that Thread and must not call Run
// while it holds the GIL. Run detects the nested call when the host function
// runs on the goroutine of an enclosing Run. A host function that blocks
// should do it inside Thread.Detach, which releases the GIL; Run is allowed
// there. It must not end its goroutine (runtime.Goexit, which testing.T.FailNow
// calls): a call of SQLite that it is in would stay in the middle, with its locks.
//
// An error of fn is raised as RuntimeError with the error's text, an error of an
// ErrorType as an exception of that type, one of Permissions as the OSError that it
// stands for, and an *Exception as itself. When the ctx of the Run is done, the
// interrupt of the Run is raised instead of the first three.
func Func(name string, fn func(*Thread, Args) (Object, error)) *HostFunction {
	if name == "" {
		panic("orochi: Func name is empty")
	}
	if fn == nil {
		panic("orochi: Func function is nil")
	}
	return &HostFunction{name: name, fn: fn}
}

func (i *Interpreter) makeHostFunction(ts *vm.ThreadState, module vm.Value, hf *HostFunction) vm.Value {
	def := &vm.PyMethodDef{
		MlName:  hf.name,
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlDoc:   functionDoc(hf.params, hf.name, "$module", hf.doc, hostFunctionDoc),
	}
	var sig *vm.HostSignature
	if hf.params != nil {
		sig = vm.NewHostSignature(hf.params, hf.name, hf.name, "")
	}
	def.MlMeth = func(callTS *vm.ThreadState, self vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
		return i.invokeHostFunction(callTS, hf, sig, args, kwnames)
	}
	return vm.PyCFunction_NewEx(def, module, vm.PyUnicode_FromString(moduleNameOf(ts, module)))
}

func moduleNameOf(ts *vm.ThreadState, module vm.Value) string {
	name := vm.PyModule_GetNameObject(ts, module)
	if name.IsNULL() {
		vm.PyErr_Clear(ts)
		return ""
	}
	s, _ := vm.PyUnicode_AsGoString(name)
	return s
}

func (i *Interpreter) invokeHostFunction(ts *vm.ThreadState, hf *HostFunction, sig *vm.HostSignature, values []vm.Value, kwnames *vm.TupleObject) vm.Value {
	thread := &Thread{interp: i, ts: ts}
	thread.enter()
	i.enterGreenlet(vm.PyThreadState_GreenletHost(ts), thread)
	defer thread.leave()

	args, ok := bindArgs(thread, sig, vm.NULL, values, kwnames)
	if !ok {
		return vm.NULL
	}
	result, err := hf.fn(thread, args)
	vm.PyThreadState_HostReturn(ts)
	if err != nil {
		thread.raiseHostError(err, "host function")
		return vm.NULL
	}
	if !result.valid() {
		thread.setException(i.runtimeError, fmt.Sprintf("host function %s returned an invalid object without an error", hf.name))
		return vm.NULL
	}
	if result.owner != nil && result.owner != i {
		thread.setException(i.runtimeError, fmt.Sprintf("host function %s returned an object of another interpreter", hf.name))
		return vm.NULL
	}
	return result.value
}

// raiseHostError raises err, the error that the host's Go code what
// returned to Python code: the Python exception of an *Exception, the OSError of a
// *fileError, an exception of the type of an ErrorType, else a RuntimeError with
// err's message. When the ctx of the Run is done, which is why most functions return
// an error then, the interrupt comes instead of the last three.
func (t *Thread) raiseHostError(err error, what string) {
	i := t.interp
	if pyerr, ok := err.(*Exception); ok && pyerr != nil && pyerr.Object.valid() {
		if pyerr.Object.owner != nil && pyerr.Object.owner != i {
			t.setException(i.runtimeError, what+" returned an exception of another interpreter")
			return
		}
		if !vm.PyExceptionInstance_Check(pyerr.Object.value) {
			t.setException(i.runtimeError, what+" returned an Exception whose object is not a BaseException instance")
			return
		}
		// An exception that no Python code has raised yet gets its __context__ here.
		// One that has it from there keeps it.
		if exc := pyerr.Object.value; vm.PyException_GetContext(exc).IsNULL() {
			vm.PyErr_SetObject(t.ts, vm.Py_TYPE(exc), exc)
		} else {
			vm.PyErr_SetRaisedException(t.ts, exc)
		}
		return
	}
	if vm.PyThreadState_CheckContext(t.ts) != 0 {
		return
	}
	if e, ok := err.(*fileError); ok && vm.PyErr_SetFromFileError(t.ts, e, e.err.Path) {
		return
	}
	msg := err.Error() // the host's too
	typed := t.raiseTyped(err, what)
	vm.PyThreadState_HostReturn(t.ts)
	if !typed {
		t.setException(i.runtimeError, msg)
	}
}

// interrupt returns the interrupt of the Run of t, which the code gets instead of
// an exception that the host makes of an error (raiseHostError), or nil when the
// ctx of the Run is not done or the code handles the interrupt already.
func (t *Thread) interrupt() error {
	if vm.PyThreadState_CheckContext(t.ts) == 0 {
		return nil
	}
	return t.pyError()
}

// Args holds the arguments of a host function in the vectorcall layout:
// positional arguments first, then the values of the keyword arguments.
// It borrows the call's storage and allocates nothing for the call itself.
type Args struct {
	thread  *Thread
	values  []vm.Value
	kwnames *vm.TupleObject
}

func (a Args) check() {
	if a.thread == nil {
		panic("orochi: invalid zero Args")
	}
	a.thread.check()
}

// Len returns the number of positional arguments.
func (a Args) Len() int {
	a.check()
	n := len(a.values)
	if a.kwnames != nil {
		n -= vm.PyTuple_GET_SIZE(a.kwnames)
	}
	return n
}

// Arg returns positional argument i. It panics when i is out of range.
func (a Args) Arg(i int) Object {
	a.check()
	if i < 0 || i >= a.Len() {
		panic("orochi: positional argument index out of range")
	}
	return a.objectAt(i)
}

// KeywordCount returns the number of keyword arguments.
func (a Args) KeywordCount() int {
	a.check()
	if a.kwnames == nil {
		return 0
	}
	return vm.PyTuple_GET_SIZE(a.kwnames)
}

// Keywords returns the keyword argument names in call order.
func (a Args) Keywords() []string {
	a.check()
	n := a.KeywordCount()
	names := make([]string, n)
	for i := range names {
		s, _ := vm.PyUnicode_AsGoString(vm.PyTuple_GET_ITEM(a.kwnames, i))
		names[i] = s
	}
	return names
}

// Keyword returns the value of the keyword argument name.
func (a Args) Keyword(name string) (Object, bool) {
	a.check()
	n := a.KeywordCount()
	base := len(a.values) - n
	for i := 0; i < n; i++ {
		keyv := vm.PyTuple_GET_ITEM(a.kwnames, i)
		key, _ := vm.PyUnicode_AsGoString(keyv)
		if key == name {
			return a.objectAt(base + i), true
		}
	}
	return Object{}, false
}

func (a Args) objectAt(i int) Object {
	return a.thread.wrap(a.values[i])
}

// Unpack converts exactly len(dest) positional arguments into dest, which
// must hold non-nil pointers. Supported destinations are *Object, *string,
// *bool, *float64, *[]byte, *int, *int8, *int16, *int32, *int64, *uint,
// *uint8, *uint16, *uint32 and *uint64. Keyword arguments make Unpack fail;
// use Keyword for them. Conversion failures are Python exceptions and can
// be returned directly by a host function.
func (a Args) Unpack(name string, dest ...any) error {
	a.check()
	if nk := a.KeywordCount(); nk != 0 {
		return a.typeError(name, fmt.Sprintf("%s() takes positional arguments only for Unpack (%d keyword given)", name, nk))
	}
	if len(dest) != a.Len() {
		return a.typeError(name, fmt.Sprintf("%s() takes exactly %d arguments (%d given)", name, len(dest), a.Len()))
	}
	for i, dst := range dest {
		if err := a.unpackOne(name, i+1, a.values[i], dst); err != nil {
			return err
		}
	}
	return nil
}

func (a Args) typeError(name, msg string) error {
	exc := vm.PyObject_CallOneArg(a.thread.ts, a.thread.interp.typeError, vm.PyUnicode_FromString(msg))
	if exc.IsNULL() {
		return a.thread.pyError()
	}
	return describeException(a.thread.ts, a.thread.interp, exc)
}

func (a Args) unpackOne(fn string, index int, value vm.Value, dst any) error {
	if dst == nil || reflect.ValueOf(dst).Kind() != reflect.Pointer || reflect.ValueOf(dst).IsNil() {
		return a.typeError(fn, fmt.Sprintf("Unpack destination %d is not a non-nil pointer", index))
	}
	obj := a.thread.wrap(value)
	switch p := dst.(type) {
	case *Object:
		*p = obj
		return nil
	case *string:
		x, err := a.thread.String(obj)
		if err == nil {
			*p = x
		}
		return err
	case *bool:
		x, err := a.thread.Bool(obj)
		if err == nil {
			*p = x
		}
		return err
	case *float64:
		x, err := a.thread.Float(obj)
		if err == nil {
			*p = x
		}
		return err
	case *[]byte:
		x, err := a.thread.Bytes(obj)
		if err == nil {
			*p = x
		}
		return err
	}

	rv := reflect.ValueOf(dst).Elem()
	if rv.Kind() == reflect.Uint || rv.Kind() == reflect.Uint8 || rv.Kind() == reflect.Uint16 || rv.Kind() == reflect.Uint32 || rv.Kind() == reflect.Uint64 {
		u, err := a.thread.uint(obj)
		if err != nil {
			return err
		}
		if rv.OverflowUint(u) {
			return a.typeError(fn, fmt.Sprintf("argument %d overflows %s", index, rv.Type()))
		}
		rv.SetUint(u)
		return nil
	}
	v, err := a.thread.Int(obj)
	if err != nil {
		if rv.Kind() == reflect.Int || rv.Kind() == reflect.Int8 || rv.Kind() == reflect.Int16 || rv.Kind() == reflect.Int32 || rv.Kind() == reflect.Int64 {
			return err
		}
		return a.typeError(fn, fmt.Sprintf("Unpack destination %d has unsupported type %s", index, reflect.TypeOf(dst)))
	}
	if rv.Kind() == reflect.Int || rv.Kind() == reflect.Int8 || rv.Kind() == reflect.Int16 || rv.Kind() == reflect.Int32 || rv.Kind() == reflect.Int64 {
		if rv.OverflowInt(v) {
			return a.typeError(fn, fmt.Sprintf("argument %d overflows %s", index, rv.Type()))
		}
		rv.SetInt(v)
		return nil
	}
	return a.typeError(fn, fmt.Sprintf("Unpack destination %d has unsupported type %s", index, reflect.TypeOf(dst)))
}
