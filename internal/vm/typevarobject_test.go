package vm

import (
	"fmt"
	"strings"
	"testing"
)

// The differential tests of typevarobject.go and typingmodule.go evaluate
// Python expressions in orochi and print the same expressions with
// CPython, and TestTypeParamsSource runs programs with the syntax of type
// parameters in both. In both interpreters of the first ones
// sys.modules['typing'] is the module of typevarFakeTyping, whose versions
// of the helpers that typevarobject.c calls return their arguments;
// TestTypeParamsSource runs its programs with that module and with
// Lib/typing.py. TestTypevarIntrinsics makes with the intrinsics, from Go,
// what CPython makes with the syntax.

// typevarFakeTyping is the source of the module that stands for typing in
// both interpreters. Its _type_check returns its argument as typing's does
// for a type (and NoneType for None) and raises typing's error for a
// tuple; the other helpers return what they were called with.
const typevarFakeTyping = `def _type_check(arg, msg):
    if arg is None:
        return type(None)
    if type(arg) is tuple:
        raise TypeError(f"{msg} Got {arg!r:.100}.")
    return arg

def _typevar_subst(self, arg):
    return ('_typevar_subst', self, arg)

def _paramspec_subst(self, arg):
    return ('_paramspec_subst', self, arg)

def _paramspec_prepare_subst(self, alias, args):
    return ('_paramspec_prepare_subst', self, alias, args)

def _typevartuple_prepare_subst(self, alias, args):
    return ('_typevartuple_prepare_subst', self, alias, args)

class _UnpackForm:
    def __getitem__(self, item):
        return ('Unpack', item)

Unpack = _UnpackForm()

class _GenericAlias:
    def __init__(self, origin, params):
        self.origin = origin
        self.params = params
    def __repr__(self):
        return f'_GenericAlias({self.origin!r}, {self.params!r})'
    def __mro_entries__(self, bases):
        return (self.origin,)

def _generic_class_getitem(cls, *args, **kwargs):
    return ('_generic_class_getitem', cls, args, kwargs)

def _generic_init_subclass(cls, *args, **kwargs):
    cls.init_subclass_args = (args, kwargs)
`

// typevarCPythonSetup installs, for CPython, the module of
// typevarFakeTyping as typing, and defines wref and r(), which prints the
// outcome of a case as typingEnv.outcome does.
const typevarCPythonSetup = `import sys, types
typing = types.ModuleType('typing')
exec(%q, typing.__dict__)
sys.modules['typing'] = typing
import _typing
from _weakref import ref as wref
def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
`

// typevarPrelude defines, in both interpreters, the names the cases use.
// FLAGS masks the flags that typevarobject.c's types set or leave out.
const typevarPrelude = `TypeVar = _typing.TypeVar
ParamSpec = _typing.ParamSpec
ParamSpecArgs = _typing.ParamSpecArgs
ParamSpecKwargs = _typing.ParamSpecKwargs
TypeVarTuple = _typing.TypeVarTuple
TypeAliasType = _typing.TypeAliasType
Generic = _typing.Generic
NoDefault = _typing.NoDefault
FLAGS = (1<<2)|(1<<3)|(1<<4)|(1<<7)|(1<<8)|(1<<9)|(1<<10)|(1<<14)
T = TypeVar('T')
TD = TypeVar('TD', default=int)
TB = TypeVar('TB', bound=int)
TC = TypeVar('TC', int, str)
P = ParamSpec('P')
PD = ParamSpec('PD', default=[int])
Ts = TypeVarTuple('Ts')
TsD = TypeVarTuple('TsD', default=(int,))
A = TypeAliasType('A', int)
AG = TypeAliasType('AG', list[T], type_params=(T, Ts))
class CG(Generic): pass
class CK(Generic, k=1): pass
`

// typevarSyntax makes, for CPython, type parameters and type aliases with
// the syntax of PEP 695.
const typevarSyntax = `def f[T1: int, T2: (int, str), T3 = int, *Ts1 = (int,), **P1 = [int]](): pass
T1, T2, T3, Ts1, P1 = f.__type_params__
type A1[X1] = list[X1]
X1, = A1.__type_params__
type A2 = int
class C1[Y1, *Ys1]: pass
Y1, Ys1 = C1.__type_params__
G1 = C1.__orig_bases__[0]
def g[TE: undefined_name](): pass
TE, = g.__type_params__
type AE = undefined2
def h[TF = undefined3](): pass
TF, = h.__type_params__
`

// typevarIntrinsics makes, for orochi, the objects of typevarSyntax with
// the intrinsics that CPython's compiler emits for it, through the tables
// of intrinsics.go, and functions that return what the compiler's
// evaluation functions return. Like those, they take the format with the
// default 1 (VALUE): typevarobject.c calls them with no arguments. The
// value function of a type alias has the alias's name, as the compiler
// names it, since 3.15 takes the alias's __qualname__ from its code.
const typevarIntrinsics = `T1 = intrinsic2(INTRINSIC_TYPEVAR_WITH_BOUND, 'T1', lambda format=1: int)
T2 = intrinsic2(INTRINSIC_TYPEVAR_WITH_CONSTRAINTS, 'T2', lambda format=1: (int, str))
T3 = intrinsic2(INTRINSIC_SET_TYPEPARAM_DEFAULT, intrinsic1(INTRINSIC_TYPEVAR, 'T3'), lambda format=1: int)
Ts1 = intrinsic2(INTRINSIC_SET_TYPEPARAM_DEFAULT, intrinsic1(INTRINSIC_TYPEVARTUPLE, 'Ts1'), lambda format=1: (int,))
P1 = intrinsic2(INTRINSIC_SET_TYPEPARAM_DEFAULT, intrinsic1(INTRINSIC_PARAMSPEC, 'P1'), lambda format=1: [int])
X1 = intrinsic1(INTRINSIC_TYPEVAR, 'X1')
def A1(format=1): return list[X1]
A1 = intrinsic1(INTRINSIC_TYPEALIAS, ('A1', (X1,), A1))
def A2(format=1): return int
A2 = intrinsic1(INTRINSIC_TYPEALIAS, ('A2', None, A2))
Y1 = intrinsic1(INTRINSIC_TYPEVAR, 'Y1')
Ys1 = intrinsic1(INTRINSIC_TYPEVARTUPLE, 'Ys1')
G1 = intrinsic1(INTRINSIC_SUBSCRIPT_GENERIC, (Y1, Ys1))
TE = intrinsic2(INTRINSIC_TYPEVAR_WITH_BOUND, 'TE', lambda format=1: undefined_name)
def AE(format=1): return undefined2
AE = intrinsic1(INTRINSIC_TYPEALIAS, ('AE', None, AE))
TF = intrinsic2(INTRINSIC_SET_TYPEPARAM_DEFAULT, intrinsic1(INTRINSIC_TYPEVAR, 'TF'), lambda format=1: undefined3)
`

// typevarEnv is a typingEnv whose sys.modules has the _typing module and
// the module of typevarFakeTyping as typing, with the globals g (of a
// module __main__) in which the cases run.
type typevarEnv struct {
	*typingEnv
	g Value
}

// newTypevarEnv makes the environment and runs typevarPrelude, and
// typevarIntrinsics when intrinsics is true, in g.
func newTypevarEnv(t *testing.T, intrinsics bool) *typevarEnv {
	t.Helper()
	te := newTypingEnv(t)
	ts := te.ts
	ts.interp.modules = newDict()
	e := &typevarEnv{typingEnv: te, g: newDict().value()}

	fake := e.ok(PyModule_New(ts, "typing"))
	e.exec(PyModule_GetDict(ts, fake), typevarFakeTyping)
	if _PyImport_SetModuleString(ts, "typing", fake) < 0 {
		t.Fatalf("sys.modules['typing']: %s", formatExceptionForPanic(ts))
	}
	m := e.ok(PyInit__typing(ts))
	if _PyImport_SetModuleString(ts, "_typing", m) < 0 {
		t.Fatalf("sys.modules['_typing']: %s", formatExceptionForPanic(ts))
	}
	weakref := e.ok(PyInit__weakref(ts))

	e.set("__name__", e.str("__main__"))
	e.set("__builtins__", ts.interp.builtins.value())
	e.set("_typing", m)
	e.set("wref", e.ok(PyObject_GetAttrString(ts, weakref, "ref")))
	if intrinsics {
		e.set("intrinsic1", e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
			n := PyLong_AsSsize_t(ts, args.ObItem[0])
			return _PyIntrinsics_UnaryFunctions[n].fn(ts, args.ObItem[1])
		})))
		e.set("intrinsic2", e.builtin(METH_VARARGS, methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
			n := PyLong_AsSsize_t(ts, args.ObItem[0])
			return _PyIntrinsics_BinaryFunctions[n].fn(ts, args.ObItem[1], args.ObItem[2])
		})))
		for name, n := range map[string]int{
			"INTRINSIC_TYPEVAR":                  INTRINSIC_TYPEVAR,
			"INTRINSIC_PARAMSPEC":                INTRINSIC_PARAMSPEC,
			"INTRINSIC_TYPEVARTUPLE":             INTRINSIC_TYPEVARTUPLE,
			"INTRINSIC_SUBSCRIPT_GENERIC":        INTRINSIC_SUBSCRIPT_GENERIC,
			"INTRINSIC_TYPEALIAS":                INTRINSIC_TYPEALIAS,
			"INTRINSIC_TYPEVAR_WITH_BOUND":       INTRINSIC_TYPEVAR_WITH_BOUND,
			"INTRINSIC_TYPEVAR_WITH_CONSTRAINTS": INTRINSIC_TYPEVAR_WITH_CONSTRAINTS,
			"INTRINSIC_SET_TYPEPARAM_DEFAULT":    INTRINSIC_SET_TYPEPARAM_DEFAULT,
		} {
			e.set(name, MakeInt(int64(n)))
		}
	}
	e.exec(e.g, typevarPrelude)
	if intrinsics {
		e.exec(e.g, typevarIntrinsics)
	}
	return e
}

// set is g[name] = v.
func (e *typevarEnv) set(name string, v Value) {
	e.t.Helper()
	if PyDict_SetItemString(e.ts, e.g, name, v) < 0 {
		e.t.Fatalf("g[%q]: %s", name, formatExceptionForPanic(e.ts))
	}
}

// exec runs the statements src with the globals g.
func (e *typevarEnv) exec(g Value, src string) {
	e.t.Helper()
	if PyRun_StringFlags(e.ts, []byte(src), Py_file_input, g, g, nil).IsNULL() {
		e.t.Fatalf("exec:\n%s\n%s", src, formatExceptionForPanic(e.ts))
	}
}

// eval returns the value of the expression py with the globals g, or NULL.
func (e *typevarEnv) eval(py string) Value {
	return PyRun_StringFlags(e.ts, []byte(py), Py_eval_input, e.g, e.g, nil)
}

// typevarDiff evaluates the expressions cases in orochi and prints them
// with CPython, after typevarPrelude, and after the objects of
// typevarSyntax when intrinsics is true, and compares the outcomes.
func typevarDiff(t *testing.T, intrinsics bool, cases []string) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, typevarCPythonSetup, typevarFakeTyping)
	b.WriteString(typevarPrelude)
	if intrinsics {
		b.WriteString(typevarSyntax)
	}
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c)
	}
	out := runCPython(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	e := newTypevarEnv(t, intrinsics)
	for i, c := range cases {
		if got := e.outcome(e.eval(c)); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c, got, want[i])
		}
	}
}

func TestTypeVar(t *testing.T) {
	typevarDiff(t, false, []string{
		// The reprs, and the errors of typevar_new_impl and its parser.
		"T",
		"TypeVar('T', covariant=True)",
		"TypeVar('T', contravariant=True)",
		"TypeVar('T', infer_variance=True)",
		"TypeVar('T', covariant=1)",
		"TypeVar('T', covariant=True, contravariant=True)",
		"TypeVar('T', covariant=True, infer_variance=True)",
		"TypeVar('T', contravariant=True, infer_variance=True)",
		"TypeVar('T', int)",
		"TypeVar('T', int, str, bound=int)",
		"TypeVar('T', bound=(1, 2))",
		"TypeVar()",
		"TypeVar(1)",
		"TypeVar('T', foo=1)",
		"TypeVar('T', name='U')",
		"TypeVar(name='U')",
		"TypeVar('T', 'int', 'str').__constraints__",

		// The members and getters.
		"(T.__name__, T.__bound__, T.__constraints__, T.__default__)",
		"(T.__covariant__, T.__contravariant__, T.__infer_variance__, T.__module__)",
		"(TB.__bound__, TB.__constraints__, TC.__bound__, TC.__constraints__)",
		"TypeVar('T', bound=None).__bound__",
		"(TD.__default__, TD.has_default(), T.has_default())",
		"TypeVar('T', default=None).__default__",
		"TypeVar('T', default=None).has_default()",
		"TypeVar('T', default=NoDefault).has_default()",
		"TypeVar('T').__module__",

		// The evaluate_* getters and _ConstEvaluator.
		"T.evaluate_bound",
		"T.evaluate_constraints",
		"T.evaluate_default",
		"TB.evaluate_bound",
		"TC.evaluate_constraints",
		"TD.evaluate_default",
		"(TB.evaluate_bound(1), TB.evaluate_bound(2), TB.evaluate_bound(3), TB.evaluate_bound(4))",
		"(TC.evaluate_constraints(1), TC.evaluate_constraints(4))",
		"TypeVar('T', default=(int,)).evaluate_default(4)",
		"TypeVar('T', default=(int, None, ..., list[int])).evaluate_default(4)",
		"TypeVar('T', default=None).evaluate_default(4)",
		"TypeVar('T', default=type(None)).evaluate_default(4)",
		"TypeVar('T', default=TC).evaluate_default(4)",
		"TypeVar('T', default=[int]).evaluate_default(4)",
		"TB.evaluate_bound(format=1)",
		"TB.evaluate_bound()",
		"TB.evaluate_bound(1, 2)",
		"TB.evaluate_bound('1')",
		"type(TB.evaluate_bound)()",
		"(type(TB.evaluate_bound).__name__, type(TB.evaluate_bound).__module__, type(TB.evaluate_bound).__qualname__)",
		"type(TB.evaluate_bound).__doc__",
		"sorted(type(TB.evaluate_bound).__dict__)",
		"hex(type(TB.evaluate_bound).__flags__ & FLAGS)",
		"type(TB.evaluate_bound).__basicsize__",

		// The methods.
		"T.__reduce__()",
		"TB.__reduce__()",
		"T.__mro_entries__((int,))",
		"T.__typing_subst__(int)",
		"T.__typing_subst__()",
		"T.__typing_prepare_subst__(list[T], ())",
		"T.__typing_prepare_subst__(list[T], (int,))",
		"T.__typing_prepare_subst__(dict[TB, T], (int,))",
		"T.__typing_prepare_subst__(dict[T, TD], ())",
		"TD.__typing_prepare_subst__(list[TD], ())",
		"TD.__typing_prepare_subst__(dict[T, TD], ())",
		"TD.__typing_prepare_subst__(dict[T, TD], [str])",
		"T.__typing_prepare_subst__(list[int], ())",
		"T.__typing_prepare_subst__(1, ())",
		"T.__typing_prepare_subst__(list[T], 1)",
		"T.__typing_prepare_subst__(list[T])",

		// | through Union.
		"T | int",
		"int | T",
		"T | TB",
		"TB | None",
		"None | T",

		// The instance dict and weak references.
		"(setattr(T, 'foo', 1), T.foo)[1]",
		"(lambda v: (setattr(v, '__module__', 'mod'), v.__module__)[1])(TypeVar('V'))",
		"T.__dict__",
		"setattr(T, '__name__', 'U')",
		"setattr(T, '__bound__', int)",
		"delattr(T, '__covariant__')",
		"(lambda a: wref(a)() is a)(T)",

		// The type.
		"type('Sub', (TypeVar,), {})",
		"setattr(TypeVar, 'x', 1)",
		"(TypeVar.__name__, TypeVar.__qualname__, TypeVar.__module__, TypeVar.__mro__)",
		"(TypeVar.__basicsize__, TypeVar.__dictoffset__, TypeVar.__weakrefoffset__, TypeVar.__itemsize__)",
		"hex(TypeVar.__flags__ & FLAGS)",
		"sorted(TypeVar.__dict__)",
		"TypeVar.__doc__",
		"TypeVar.__text_signature__",
		"TypeVar.__typing_subst__.__text_signature__",
		"TypeVar.__typing_prepare_subst__.__text_signature__",
		"TypeVar.has_default.__text_signature__",
		"TypeVar.__reduce__.__text_signature__",
		"TypeVar.__mro_entries__.__text_signature__",
		"(TypeVar.__default__.__doc__, TypeVar.__bound__.__doc__, TypeVar.__name__.__doc__)",
	})
}

func TestParamSpec(t *testing.T) {
	typevarDiff(t, false, []string{
		"P",
		"ParamSpec('P', covariant=True)",
		"ParamSpec('P', contravariant=True)",
		"ParamSpec('P', infer_variance=True)",
		"ParamSpec('P', covariant=True, contravariant=True)",
		"ParamSpec('P', contravariant=True, infer_variance=True)",
		"ParamSpec()",
		"ParamSpec(1)",
		"ParamSpec('P', 1)",
		"ParamSpec('P', foo=1)",
		"(P.__name__, P.__bound__, P.__default__, P.__module__)",
		"(P.__covariant__, P.__contravariant__, P.__infer_variance__)",
		"ParamSpec('P', bound=int).__bound__",
		"ParamSpec('P', bound=(1,))",
		"ParamSpec('P', bound=None).__bound__",
		"(PD.__default__, PD.has_default(), P.has_default())",
		"P.evaluate_default",
		"PD.evaluate_default",
		"(PD.evaluate_default(1), PD.evaluate_default(4))",
		"ParamSpec('P', default=None).evaluate_default(4)",

		// ParamSpecArgs and ParamSpecKwargs.
		"(P.args, P.kwargs, PD.args)",
		"(P.args.__origin__ is P, P.kwargs.__origin__ is P)",
		"(ParamSpecArgs(1), ParamSpecArgs('x'), ParamSpecKwargs(1), ParamSpecKwargs(P))",
		"ParamSpecArgs()",
		"ParamSpecArgs(1, 2)",
		"ParamSpecArgs(origin=P)",
		"ParamSpecKwargs(foo=P)",
		"(P.args == P.args, P.args != P.args, P.args == PD.args, P.args == P.kwargs, P.args == ParamSpecArgs(P))",
		"(P.kwargs == P.kwargs, P.kwargs != PD.kwargs, P.kwargs == 1)",
		"P.args < P.args",
		"hash(P.args)",
		"hash(P.kwargs)",
		"P.args.__mro_entries__(())",
		"P.kwargs.__mro_entries__(())",
		"setattr(P.args, 'x', 1)",
		"setattr(P.args, '__origin__', 1)",
		"(lambda a: wref(a)() is a)(P.args)",
		"(lambda a: wref(a)() is a)(P.kwargs)",

		// The methods of ParamSpec.
		"P.__reduce__()",
		"P.__mro_entries__(())",
		"P.__typing_subst__(int)",
		"P.__typing_prepare_subst__(1, 2)",
		"P.__typing_prepare_subst__(1)",
		"P | int",
		"int | P",
		"P.args | int",
		"(setattr(P, 'foo', 2), P.foo)[1]",
		"(lambda a: wref(a)() is a)(P)",

		// The types.
		"sorted(ParamSpec.__dict__)",
		"sorted(ParamSpecArgs.__dict__)",
		"sorted(ParamSpecKwargs.__dict__)",
		"(ParamSpec.__basicsize__, ParamSpec.__dictoffset__, ParamSpec.__weakrefoffset__)",
		"(ParamSpecArgs.__basicsize__, ParamSpecArgs.__dictoffset__, ParamSpecArgs.__weakrefoffset__)",
		"(hex(ParamSpec.__flags__ & FLAGS), hex(ParamSpecArgs.__flags__ & FLAGS), hex(ParamSpecKwargs.__flags__ & FLAGS))",
		"ParamSpec.__doc__",
		"ParamSpecArgs.__doc__",
		"ParamSpecKwargs.__doc__",
		"(ParamSpecArgs.__module__, ParamSpecArgs.__qualname__, ParamSpecKwargs.__name__, ParamSpec.__name__)",
		"(ParamSpec.args.__doc__, ParamSpec.kwargs.__doc__, ParamSpec.__default__.__doc__)",
		"ParamSpecArgs.__origin__.__doc__",
		"type('Sub', (ParamSpecArgs,), {})",
	})
}

func TestTypeVarTuple(t *testing.T) {
	typevarDiff(t, false, []string{
		"Ts",
		"(Ts.__name__, Ts.__module__, TypeVarTuple('Ts').__module__)",
		"TypeVarTuple()",
		"TypeVarTuple(1)",
		"TypeVarTuple('Ts', 1)",
		"TypeVarTuple('Ts', bound=int)",
		"(Ts.__default__, Ts.has_default(), TsD.__default__, TsD.has_default())",
		"Ts.evaluate_default",
		"TsD.evaluate_default",
		"(TsD.evaluate_default(1), TsD.evaluate_default(4))",
		"TypeVarTuple('Ts', default=None).__default__",
		"list(Ts)",
		"list(TsD)",
		"Ts.__typing_subst__(int)",
		"Ts.__typing_prepare_subst__(1, 2)",
		"Ts.__typing_prepare_subst__()",
		"Ts.__reduce__()",
		"Ts.__mro_entries__(())",
		"Ts | int",
		"(setattr(Ts, 'foo', 2), Ts.foo)[1]",
		"(lambda a: wref(a)() is a)(Ts)",
		"setattr(Ts, '__name__', 'Us')",
		"sorted(TypeVarTuple.__dict__)",
		"(TypeVarTuple.__basicsize__, TypeVarTuple.__dictoffset__, TypeVarTuple.__weakrefoffset__)",
		"hex(TypeVarTuple.__flags__ & FLAGS)",
		"TypeVarTuple.__doc__",
		"TypeVarTuple.__default__.__doc__",
		"type('Sub', (TypeVarTuple,), {})",
	})
}

func TestTypeAliasType(t *testing.T) {
	typevarDiff(t, false, []string{
		"A",
		"(A.__name__, A.__value__, A.__type_params__, A.__parameters__, A.__module__)",
		"AG",
		"(AG.__value__, AG.__type_params__, AG.__parameters__)",
		"A.evaluate_value",
		"(A.evaluate_value(1), A.evaluate_value(4), AG.evaluate_value(4))",
		"(A.__reduce__(), AG.__reduce__())",
		"A[int]",
		"AG[int]",
		"AG[int, str]",
		"AG[int].__origin__ is AG",
		"A | int",
		"int | A",
		"A | None",
		"None | A",
		"A | AG",
		"list(A)",
		"TypeAliasType('A', int, type_params=[T])",
		"TypeAliasType('A', int, type_params=None)",
		"TypeAliasType('A', int, type_params=()).__type_params__",
		"TypeAliasType('A', int, type_params=(TD, T))",
		"TypeAliasType('A', int, type_params=(T, TD)).__type_params__",
		"TypeAliasType('A', int, type_params=(PD, Ts))",
		"TypeAliasType('A', int, type_params=(TsD, P)).__type_params__",
		"TypeAliasType('A', int, type_params=(1,))",
		"TypeAliasType()",
		"TypeAliasType('A')",
		"TypeAliasType(1, int)",
		"TypeAliasType('A', int, (T,))",
		"TypeAliasType('A', int, foo=1)",
		"TypeAliasType(name='A', value=int)",
		"TypeAliasType('A', value=int).__module__",
		"setattr(A, '__name__', 'B')",
		"setattr(A, '__value__', 1)",
		"setattr(A, 'foo', 1)",
		"wref(A)",
		"type('Sub', (TypeAliasType,), {})",
		"sorted(TypeAliasType.__dict__)",
		"hex(TypeAliasType.__flags__ & FLAGS)",
		"TypeAliasType.__doc__",
		"TypeAliasType.__text_signature__",
		"TypeAliasType.__basicsize__",
		"(TypeAliasType.__module__, TypeAliasType.__name__, TypeAliasType.__qualname__)",
		"(TypeAliasType.__value__.__doc__, TypeAliasType.evaluate_value.__doc__, TypeAliasType.__type_params__.__doc__)",
		"TypeAliasType.__reduce__.__text_signature__",
	})
}

func TestGenericAndNoDefault(t *testing.T) {
	typevarDiff(t, false, []string{
		"Generic",
		"(Generic.__module__, Generic.__name__, Generic.__qualname__, Generic.__mro__)",
		"sorted(Generic.__dict__)",
		"hex(Generic.__flags__ & FLAGS)",
		"Generic.__doc__",
		"Generic.__basicsize__",
		"Generic[T]",
		"Generic[T, Ts]",
		"Generic.__class_getitem__(1, 2, k=3)",
		"Generic.__class_getitem__()",
		"Generic.__init_subclass__.__doc__",
		"Generic.__class_getitem__.__doc__",
		"(CG.init_subclass_args, CK.init_subclass_args, CG.__mro__)",
		"(Generic.__init_subclass__(1, x=2), Generic.init_subclass_args)",
		"type(Generic()).__name__",
		"(setattr(Generic, 'x_', 1), Generic.x_)[1]",

		"NoDefault",
		"type(NoDefault)",
		"type(NoDefault)() is NoDefault",
		"type(NoDefault)(1)",
		"type(NoDefault)(x=1)",
		"NoDefault.__reduce__()",
		"(type(NoDefault).__name__, type(NoDefault).__module__, type(NoDefault).__qualname__)",
		"type(NoDefault).__doc__",
		"type(NoDefault).__text_signature__",
		"sorted(type(NoDefault).__dict__)",
		"hex(type(NoDefault).__flags__ & FLAGS)",
		"setattr(NoDefault, 'x', 1)",
		"type('Sub', (type(NoDefault),), {})",

		// The _typing module.
		"sorted(k for k in vars(_typing) if not k.startswith('__'))",
		"(_typing.__name__, _typing.__doc__)",
		"_typing._idfunc(5)",
		"_typing._idfunc()",
		"_typing._idfunc(1, 2)",
		"_typing._idfunc(x=1)",
		"(_typing._idfunc.__text_signature__, _typing._idfunc.__doc__)",
		"_typing.Union is type(int | str)",
		"(_typing.TypeVar is TypeVar, _typing.TypeAliasType is type(A), _typing.NoDefault is NoDefault)",
	})
}

func TestTypevarIntrinsics(t *testing.T) {
	typevarDiff(t, true, []string{
		"(T1, T2, T3, Ts1, P1, X1, A1, A2, Y1, Ys1)",
		"(type(T1) is TypeVar, type(Ts1) is TypeVarTuple, type(P1) is ParamSpec, type(A1) is TypeAliasType)",
		"(T1.__bound__, T1.evaluate_bound(1), T1.__constraints__, T1.evaluate_constraints)",
		"(T1.__default__, T1.has_default(), T1.evaluate_default)",
		"(T1.__infer_variance__, T1.__covariant__, T1.__contravariant__)",
		"(T1.__module__, P1.__module__, Ts1.__module__, A1.__module__, A2.__module__)",
		"(T2.__bound__, T2.evaluate_bound, T2.__constraints__, T2.evaluate_constraints(1))",
		"(T3.__default__, T3.has_default(), T3.evaluate_default(1), T3.__bound__)",
		"(Ts1.__default__, Ts1.has_default(), Ts1.evaluate_default(1))",
		"(P1.__default__, P1.has_default(), P1.evaluate_default(1), P1.__bound__, P1.__infer_variance__)",
		"P1.args",
		"(A1.__value__, A1.__type_params__, A1.__parameters__, A1.evaluate_value(1))",
		"A1[int]",
		"(A2.__value__, A2.__type_params__, A2.__parameters__)",
		"A2[int]",
		"G1",

		// Lazy evaluation: an error is raised each time, a value is kept.
		"TE.__bound__",
		"TE.__bound__",
		"globals().__setitem__('undefined_name', int)",
		"TE.__bound__",
		"globals().__delitem__('undefined_name')",
		"TE.__bound__",
		"TE.evaluate_bound(1)",
		"AE.__value__",
		"globals().__setitem__('undefined2', str)",
		"AE.__value__",
		"globals().__delitem__('undefined2')",
		"AE.__value__",
		"TF.has_default()",
		"TF.__default__",
		"TypeAliasType('A', int, type_params=(TF, T)).__type_params__",
		"globals().__setitem__('undefined3', bytes)",
		"(TF.__default__, TF.has_default())",
		"TypeAliasType('A', int, type_params=(TF, T))",
	})
}

// typevarSourcePrelude installs the module of typevarFakeTyping as typing
// in a program and defines report(),
// which prints the outcome of a function as r() does.
const typevarSourcePrelude = `import sys
typing = type(sys)('typing')
exec(%q, typing.__dict__)
sys.modules['typing'] = typing
def report(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
`

// TestTypeParamsSource runs programs with the syntax of type parameters
// and type aliases in orochi and CPython and compares what they print.
func TestTypeParamsSource(t *testing.T) {
	prelude := fmt.Sprintf(typevarSourcePrelude, typevarFakeTyping)
	t.Run("helpers", func(t *testing.T) { testTypeParamsSource(t, prelude) })
	_, report, _ := strings.Cut(prelude, "sys.modules['typing'] = typing\n")
	t.Run("typing", func(t *testing.T) { testTypeParamsSource(t, "import sys, typing\n"+report) })
}

func testTypeParamsSource(t *testing.T, prelude string) {
	t.Run("functions", func(t *testing.T) {
		checkSameAsCPython(t, prelude+`def f[T: int, U: (int, str), V = int, *Ts = (int,), **P = [int]](): pass
T, U, V, Ts, P = f.__type_params__
print(f.__type_params__, type(T).__name__, type(Ts).__name__, type(P).__name__)
print(T.__bound__, U.__constraints__, V.__default__, Ts.__default__, P.__default__)
print(T.__bound__, U.__bound__, V.__bound__, V.__constraints__, P.__bound__)
print(T.__name__, T.__infer_variance__, T.__covariant__, T.__module__, P.__module__, Ts.__module__)
print(P.args, P.kwargs, P.args.__origin__ is P, P.args == P.args, P.args == P.kwargs)
print(T.has_default(), V.has_default(), Ts.has_default(), P.has_default())
print(T.evaluate_bound(1), U.evaluate_constraints(1), V.evaluate_default(1))
print(Ts.evaluate_default(1), P.evaluate_default(1), T.evaluate_default, U.evaluate_bound)
print(T.__reduce__(), Ts.__reduce__(), P.__reduce__())
print(list(Ts), T.__typing_subst__(int))
report(lambda: P.__typing_subst__(int))
report(lambda: P.__typing_subst__([int, str]))
report(lambda: Ts.__typing_subst__(int))
report(lambda: T.__typing_prepare_subst__(list[T], ()))
report(lambda: V.__typing_prepare_subst__(dict[T, V], (str,)))
print(T | int, int | T, None | T, P | None)
for base in T, U, Ts, P, P.args, P.kwargs:
    try:
        class E(base): pass
    except TypeError as e:
        print(e)
class K:
    def m[S](self): pass
    type L = int
print(K.m.__type_params__, K.L, K.L.__module__, K.L.__value__)
`)
	})
	t.Run("lazy evaluation", func(t *testing.T) {
		checkSameAsCPython(t, prelude+`order = []
def log(name, value):
    order.append(name)
    return value
def h[B: log('bound', int), C: (log('c1', int), log('c2', str)), D = log('default', bytes)](): pass
B, C, D = h.__type_params__
print(order)
print(D.__default__, B.__bound__, C.__constraints__, order)
print(D.__default__, B.__bound__, C.__constraints__, order)
print(B.evaluate_bound(1), order)
def g[W: undefined_name, X = undefined_name, *Y = undefined_name](): pass
W, X, Y = g.__type_params__
report(lambda: W.__bound__)
report(lambda: X.__default__)
report(lambda: Y.__default__)
print(X.has_default(), Y.has_default())
undefined_name = str
print(W.__bound__, X.__default__, Y.__default__)
del undefined_name
print(W.__bound__, X.__default__, Y.__default__)
report(lambda: W.evaluate_bound(1))
`)
	})
	t.Run("type aliases", func(t *testing.T) {
		checkSameAsCPython(t, prelude+`type A = int
type G[T, *Ts] = dict[T, Ts]
print(A, type(A).__name__, A.__name__, A.__value__, A.__type_params__, A.__parameters__)
print(G, G.__type_params__, G.__parameters__, G.__module__, A.__module__)
print(G.__value__, G[int, str], G[int].__origin__ is G, A.evaluate_value(1))
report(lambda: A[int])
print(A | int, int | A, A | None, None | A, A | G)
print(A.__reduce__(), G.__reduce__(), list(A))
type Lazy = undefined2
report(lambda: Lazy.__value__)
undefined2 = bytes
print(Lazy.__value__)
del undefined2
print(Lazy.__value__)
report(lambda: setattr(A, '__value__', 1))
report(lambda: setattr(A, 'x', 1))
`)
	})
	t.Run("generic classes", func(t *testing.T) {
		checkSameAsCPython(t, prelude+`class C[T, *Ts]: pass
class D[T = int](C): pass
print(C.__type_params__, C.__orig_bases__, C.__mro__, getattr(C, 'init_subclass_args', None))
print(D.__type_params__, D.__type_params__[0].__default__, D.__orig_bases__, D.__mro__)
print(C[int], C[int, str])
try:
    class F[T](dict, x=1): pass
    print(F.__orig_bases__, F.__mro__, getattr(F, 'init_subclass_args', None))
except TypeError as e: print(e)
`)
	})
}

// TestTypevarObjectErrors checks the errors of typevarobject.go's
// functions that CPython's code cannot reach: the messages are those of
// typevarobject.c.
func TestTypevarObjectErrors(t *testing.T) {
	ts := newTestThreadState(t)
	e := &typingEnv{t: t, ts: ts}
	if got, want := e.outcome(_Py_set_typeparam_default(ts, MakeInt(1), Py_None)),
		"TypeError: Expected a type param, got 1"; got != want {
		t.Errorf("_Py_set_typeparam_default(1, None)\n got: %s\nwant: %s", got, want)
	}
	generic := ts.interp.cachedObjects.genericType
	ts.interp.cachedObjects.genericType = nil
	got := e.outcome(_Py_subscript_generic(ts, emptyTuple.value()))
	ts.interp.cachedObjects.genericType = generic
	if want := "SystemError: Cannot find Generic type"; got != want {
		t.Errorf("_Py_subscript_generic(()) without Generic\n got: %s\nwant: %s", got, want)
	}
}

// TestGenericTypesPerInterpreter checks that each interpreter has types of
// its own (CPython's interp->cached_objects), which _Py_clear_generic_types
// clears.
func TestGenericTypesPerInterpreter(t *testing.T) {
	ts1 := newTestThreadState(t)
	ts2 := newTestThreadState(t)
	c1, c2 := &ts1.interp.cachedObjects, &ts2.interp.cachedObjects
	for _, p := range []struct {
		name   string
		t1, t2 *TypeObject
	}{
		{"generic", c1.genericType, c2.genericType},
		{"typevar", c1.typevarType, c2.typevarType},
		{"typevartuple", c1.typevartupleType, c2.typevartupleType},
		{"paramspec", c1.paramspecType, c2.paramspecType},
		{"paramspecargs", c1.paramspecargsType, c2.paramspecargsType},
		{"paramspeckwargs", c1.paramspeckwargsType, c2.paramspeckwargsType},
		{"constevaluator", c1.constevaluatorType, c2.constevaluatorType},
	} {
		if p.t1 == nil || p.t2 == nil || p.t1 == p.t2 {
			t.Errorf("%s: the types of two interpreters are %p and %p", p.name, p.t1, p.t2)
		}
	}
	_Py_clear_generic_types(ts2.interp)
	if c2.genericType != nil || c2.typevarType != nil || c2.typevartupleType != nil ||
		c2.paramspecType != nil || c2.paramspecargsType != nil || c2.paramspeckwargsType != nil ||
		c2.constevaluatorType != nil {
		t.Errorf("_Py_clear_generic_types left %+v", *c2)
	}
}

// TestTypeParamsHiddenVariables changes the hidden variables of the scope of
// type parameters through frame.f_locals. CPython only asserts that the
// defaults of a function are a tuple and a dict and the parameters of a
// class a tuple, and crashes with other objects.
func TestTypeParamsHiddenVariables(t *testing.T) {
	out, stderr, _ := runOrochi(`import sys
def change(name, value, source):
    def trace(frame, event, arg):
        if name in frame.f_code.co_varnames + frame.f_code.co_cellvars:
            frame.f_trace_opcodes = True
            if name in frame.f_locals:
                frame.f_locals[name] = value
        return trace
    d = {}
    sys.settrace(trace)
    try:
        exec(source, d)
    except Exception as e:
        d['x'] = repr(e)
    finally:
        sys.settrace(None)
    print(name, value, d['x'])
class T(tuple): pass
class D(dict): pass
for value in 5, 'x', [1], None, (), (1, 2), T((3,)):
    change('.defaults', value, '''
def f[T](a=1): return a
try: x = f()
except TypeError as e: x = e''')
for value in 5, (), None, {}, {'b': 5}, D(b=6):
    change('.kwdefaults', value, '''
def f[T](a=1, *, b=2): return b
try: x = f()
except TypeError as e: x = e''')
for value in 5, 'x', [1], None:
    change('.type_params', value, '''
class C[T]: pass
x = C''')
`)
	want := `.defaults 5 SystemError('non-tuple default args')
.defaults x SystemError('non-tuple default args')
.defaults [1] SystemError('non-tuple default args')
.defaults None f() missing 1 required positional argument: 'a'
.defaults () f() missing 1 required positional argument: 'a'
.defaults (1, 2) 2
.defaults (3,) 3
.kwdefaults 5 SystemError('non-dict keyword only default args')
.kwdefaults () SystemError('non-dict keyword only default args')
.kwdefaults None f() missing 1 required keyword-only argument: 'b'
.kwdefaults {} f() missing 1 required keyword-only argument: 'b'
.kwdefaults {'b': 5} 5
.kwdefaults {'b': 6} 6
.type_params 5 SystemError('non-tuple type parameters')
.type_params x SystemError('non-tuple type parameters')
.type_params [1] SystemError('non-tuple type parameters')
.type_params None SystemError('non-tuple type parameters')
`
	if out != want || stderr != "" {
		t.Errorf("got\n%s%s\nwant\n%s", out, stderr, want)
	}
}
