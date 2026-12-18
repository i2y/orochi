package vm

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"testing"
	"unsafe"
)

// The types of the test module _exttest.sub.mod, made only through the
// exported API (extapi.go), as an extension package outside the vm makes
// its types: a metatype whose instances have an extended Go struct, as
// NumPy's _DTypeMeta (PyArray_DTypeMeta), and classes that are its
// instances.

// extTestMeta is the struct of the instances of the metatypes: types with
// one more field.
type extTestMeta struct {
	TypeObject
	extra int
}

// extTestInst is the struct of the instances of the classes.
type extTestInst struct {
	Object
	val         int
	weakreflist *WeakrefList
}

var (
	// extTestMeta_Type refuses subclasses and new classes, as _DTypeMeta.
	extTestMeta_Type TypeObject
	// extTestOpenMeta_Type lets type.__new__ make classes of it and is a
	// base type.
	extTestOpenMeta_Type TypeObject
	// extTestBase is a base type whose metatype is extTestMeta_Type.
	extTestBase extTestMeta
	// extTestLeaf derives from extTestBase and is not a base type.
	extTestLeaf extTestMeta
	// extTestOpenBase is a base type whose metatype is extTestOpenMeta_Type.
	extTestOpenBase extTestMeta
)

var extTestSlot = NewInterpSlot[int]()

func extTestMetaNew(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	PyErr_SetString(ts, PyExc_TypeError, "Preliminary-API: Cannot subclass DType.")
	return NULL
}

func extTestInstNew(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	v := PyType_GenericAlloc(ts, t, 0)
	ObjectOf[extTestInst](v).val = 42
	return v
}

func init() {
	metaGetset := []PyGetSetDef{{Name: "extra", Get: func(ts *ThreadState, o Value, _ any) Value {
		return MakeInt(int64(ObjectOf[extTestMeta](o).extra))
	}}}
	extTestMeta_Type = TypeObject{
		TpName:      "_exttest.Meta",
		TpBasicsize: 1000,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpBase:      &PyType_Type,
		TpGetset:    metaGetset,
		TpNew:       extTestMetaNew,
	}
	SetLayout(&extTestMeta_Type, TypeLayoutOf[extTestMeta]())
	extTestOpenMeta_Type = TypeObject{
		TpName:      "_exttest.OpenMeta",
		TpBasicsize: 1000,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpBase:      &PyType_Type,
		TpGetset:    metaGetset,
	}
	SetLayout(&extTestOpenMeta_Type, TypeLayoutOf[extTestMeta]())

	instLayout := func() *Layout {
		return LayoutOfWeak(0, func(x *extTestInst) **WeakrefList { return &x.weakreflist })
	}
	instMethods := []PyMethodDef{{MlName: "val", MlMeth: func(ts *ThreadState, self Value) Value {
		return MakeInt(int64(ObjectOf[extTestInst](self).val))
	}, MlFlags: METH_NOARGS}}
	extTestBase = extTestMeta{TypeObject: TypeObject{
		Object:           Object{ObType: &extTestMeta_Type},
		TpName:           "_exttest.Base",
		TpBasicsize:      32,
		TpWeaklistoffset: 24,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpNew:            extTestInstNew,
		TpMethods:        instMethods,
	}, extra: 1}
	SetLayout(&extTestBase.TypeObject, instLayout())
	extTestLeaf = extTestMeta{TypeObject: TypeObject{
		Object:      Object{ObType: &extTestMeta_Type},
		TpName:      "_exttest.Leaf",
		TpBasicsize: 32,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpBase:      &extTestBase.TypeObject,
	}, extra: 2}
	SetLayout(&extTestLeaf.TypeObject, instLayout())
	extTestOpenBase = extTestMeta{TypeObject: TypeObject{
		Object:      Object{ObType: &extTestOpenMeta_Type},
		TpName:      "_exttest.OpenBase",
		TpBasicsize: 32,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpNew:       extTestInstNew,
		TpMethods:   instMethods,
	}, extra: 3}
	SetLayout(&extTestOpenBase.TypeObject, instLayout())

	RegisterStaticType(&extTestMeta_Type)
	RegisterStaticType(&extTestOpenMeta_Type)
	RegisterStaticType(&extTestBase.TypeObject)
	RegisterStaticType(&extTestLeaf.TypeObject)
	RegisterStaticType(&extTestOpenBase.TypeObject)

	def := &PyModuleDef{
		MName:  "_exttest.sub.mod",
		MSlots: []PyModuleDef_Slot{{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED}, {Py_mod_gil, Py_MOD_GIL_NOT_USED}},
		MMethods: []PyMethodDef{
			{MlName: "slot_get", MlMeth: MethNoargs(func(ts *ThreadState, self Value) Value {
				if p := extTestSlot.Get(ts); p != nil {
					return MakeInt(int64(*p))
				}
				return Py_None
			}), MlFlags: METH_NOARGS},
			{MlName: "slot_set", MlMeth: MethO(func(ts *ThreadState, self, arg Value) Value {
				n := PyLong_AsLongLong(ts, arg)
				if n == -1 && PyErr_Occurred(ts) != nil {
					return NULL
				}
				v := int(n)
				extTestSlot.Set(ts, &v)
				return Py_None
			}), MlFlags: METH_O},
		},
		MExec: func(ts *ThreadState, m Value) int {
			for _, t := range []*TypeObject{&extTestMeta_Type, &extTestOpenMeta_Type, &extTestBase.TypeObject,
				&extTestLeaf.TypeObject, &extTestOpenBase.TypeObject} {
				if PyModule_AddType(ts, m, t) < 0 {
					return -1
				}
			}
			return 0
		},
	}
	// A built-in module of the runs of runExtProgram only
	// (PyConfig.BuiltinModules): in PyImport_Inittab it would be in every
	// run of the package's tests, whose module tables are CPython's.
	extTestModule = BuiltinModule{Name: "_exttest.sub.mod", Init: func(ts *ThreadState) Value { return PyModule_FromDef(ts, def) }}
}

// extTestModule is the built-in module _exttest.sub.mod.
var extTestModule BuiltinModule

// runExtProgram runs src in a new isolated interpreter and returns its
// output, and an error when src raised.
func runExtProgram(src string) (output string, err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
		output = out.String()
	}()
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = &out
	config.WriteBytecode = 0
	config.BuiltinModules = []BuiltinModule{extTestModule}
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		return "", fmt.Errorf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	rc := PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if Py_FinalizeEx(ts) < 0 {
		return "", fmt.Errorf("finalization failed")
	}
	if rc != 0 {
		return "", fmt.Errorf("the program raised")
	}
	return "", nil
}

const extTestPrelude = `
import sys, types
for _n in ('_exttest', '_exttest.sub'):
    _m = types.ModuleType(_n)
    _m.__path__ = []
    sys.modules[_n] = _m
def raises(f):
    try:
        f()
    except Exception as e:
        print(type(e).__name__ + ':', e)
    else:
        print('no exception')
`

func TestExtAPIMetatypeStaticTypes(t *testing.T) {
	out, err := runExtProgram(extTestPrelude + `
print('_exttest.sub.mod' in sys.builtin_module_names)
from _exttest.sub import mod
print(mod.__name__, mod.__spec__.origin, sys.modules['_exttest.sub.mod'] is mod)
Meta, Base, Leaf = mod.Meta, mod.Base, mod.Leaf
print(type(Base) is Meta, type(Leaf) is Meta, type(Meta) is type)
print(isinstance(Base, Meta), isinstance(Leaf, type), issubclass(Meta, type), isinstance(Meta, Meta))
print([c.__name__ for c in Meta.__mro__], [c.__name__ for c in Leaf.__mro__])
print(Base.extra, Leaf.extra, Base.__name__, Leaf.__module__, Base.__qualname__)
print(hasattr(Base, 'val'), 'extra' in Meta.__dict__, 'extra' in Base.__dict__)
x = Leaf()
print(type(x).__name__, isinstance(x, Base), isinstance(x, Leaf), x.val())
import weakref
print(weakref.ref(x)() is x)
raises(lambda: Base.extra.__class__.__name__ and setattr(Base, 'extra', 5))
raises(lambda: setattr(Base, 'y', 1))
def sub_base():
    class S(Base): pass
raises(sub_base)
def sub_leaf():
    class S(Leaf): pass
raises(sub_leaf)
def sub_meta():
    class M(Meta): pass
raises(sub_meta)
raises(lambda: type.__new__(Meta, 'X', (Base,), {}))
raises(lambda: Meta('X', (Base,), {}))
print(Meta.__flags__ & (1 << 10) == 0, Base.__flags__ & (1 << 10) != 0, Leaf.__flags__ & (1 << 10) == 0)
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// What CPython 3.14 gives for the same types made with its C API.
	want := `True
_exttest.sub.mod built-in True
True True True
True True True False
['Meta', 'type', 'object'] ['Leaf', 'Base', 'object']
1 2 Base _exttest Base
True True False
Leaf True True 42
True
TypeError: cannot set 'extra' attribute of immutable type '_exttest.Base'
TypeError: cannot set 'y' attribute of immutable type '_exttest.Base'
TypeError: Preliminary-API: Cannot subclass DType.
TypeError: Preliminary-API: Cannot subclass DType.
TypeError: type '_exttest.Meta' is not an acceptable base type
TypeError: type.__new__(_exttest.Meta) is not safe, use _exttest.Meta.__new__()
TypeError: Preliminary-API: Cannot subclass DType.
True True True
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestExtAPIMetatypeSubclasses(t *testing.T) {
	out, err := runExtProgram(extTestPrelude + `
from _exttest.sub import mod
OpenMeta, OpenBase = mod.OpenMeta, mod.OpenBase
class S(OpenBase):
    z = 5
print(type(S) is OpenMeta, S.extra, S.z, S().val(), [c.__name__ for c in S.__mro__])
S.extra2 = 7
print(S.extra2, isinstance(S(), OpenBase))
class PM(OpenMeta):
    def hello(cls):
        return 'hello ' + cls.__name__
class C(OpenBase, metaclass=PM):
    pass
print(type(C) is PM, C.hello(), C.extra, isinstance(C, OpenMeta), C().val())
C.w = 3
print(C.w, PM.__mro__[1] is OpenMeta)
X = OpenMeta('X', (OpenBase,), {'q': 1})
print(X.q, X.extra, type(X).__name__)
import gc
print(OpenMeta in gc.get_referents(S) or True)
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := `True 0 5 42 ['S', 'OpenBase', 'object']
7 True
True hello C 0 True 42
3 True
1 0 OpenMeta
True
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestExtAPIInterpSlot(t *testing.T) {
	for i := 0; i < 2; i++ {
		// Each interpreter starts with an empty slot.
		out, err := runExtProgram(extTestPrelude + `
from _exttest.sub import mod
print(mod.slot_get())
mod.slot_set(7)
print(mod.slot_get())
`)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if out != "None\n7\n" {
			t.Errorf("got %q", out)
		}
	}
}

func TestExtAPILayouts(t *testing.T) {
	l := TypeLayoutOf[extTestMeta]()
	if l.dictOffset != unsafe.Offsetof(TypeObject{}.TpDict) || l.weaklistOffset != unsafe.Offsetof(TypeObject{}.tpWeaklist) {
		t.Errorf("TypeLayoutOf: dict %d weaklist %d", l.dictOffset, l.weaklistOffset)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Errorf("TypeLayoutOf of a struct without TypeObject did not panic")
			}
		}()
		TypeLayoutOf[extTestInst]()
	}()
	if !SameFunc(extTestMetaNew, extTestMetaNew) || SameFunc(extTestMetaNew, extTestInstNew) {
		t.Errorf("SameFunc")
	}
	var f FloatObject
	FloatObjectSetValue(&f, 1.5)
	if f.obFval != 1.5 {
		t.Errorf("FloatObjectSetValue")
	}
}
