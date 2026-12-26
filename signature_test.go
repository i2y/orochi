package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// signatureCases are declarations that the tests compare with a def of the same
// parameters.
var signatureCases = []string{
	"",
	"a",
	"a, /",
	"a, b",
	"a, /, b",
	"a, b=2",
	"a=1, b=2, /",
	"a, /, b=2, *, c",
	"*, c",
	"*, c, d=4",
	"a, b=2, /, c=3, *, d, e=5",
	"first, second=None, *, third=(1, 'x', -2.5), fourth=b'\\x00'",
	"new, new_=-1",
	"a = 1 , *,  b = 'x, y)'  # a comment",
}

// signatureModule returns a module with the functions f0, f1 and so on and the class
// K with the methods m0, m1 and so on, one for each of signatureCases, which return
// the tuple of their arguments, and af0 and am0, which do so when they are awaited.
func signatureModule() *Module {
	members := Members{}
	def := ClassDef[int]{
		Name:         "K",
		Methods:      map[string]Method[int]{},
		AsyncMethods: map[string]AsyncMethod[int]{},
		Signatures:   map[string]string{},
	}
	tuple := func(t *Thread, args Args) (Object, error) {
		if args.KeywordCount() != 0 {
			return Object{}, errors.New("there are keywords")
		}
		items := make([]Object, args.Len())
		for i := range items {
			items[i] = args.Arg(i)
		}
		return t.NewTuple(items...)
	}
	work := func(t *Thread, args Args) (AsyncWork, error) {
		res, err := tuple(t, args)
		return func(context.Context) (any, error) {
			return AsyncResult(func(*Thread) (Object, error) { return res, nil }), nil
		}, err
	}
	for i, params := range signatureCases {
		f, m, af, am := fmt.Sprint("f", i), fmt.Sprint("m", i), fmt.Sprint("af", i), fmt.Sprint("am", i)
		members[f] = Func(f, tuple).Signature(params)
		members[af] = AsyncFunc(af, work).Signature(params)
		def.Methods[m] = func(t *Thread, _ int, args Args) (Object, error) { return tuple(t, args) }
		def.AsyncMethods[am] = func(t *Thread, _ int, args Args) (AsyncWork, error) { return work(t, args) }
		def.Signatures[m], def.Signatures[am] = params, params
	}
	def.New = func(*Thread, Args) (int, error) { return 1, nil }
	members["K"] = NewClass(def)
	members["cases"] = signatureCases
	return NewModule("sig", members)
}

// TestSignatureAsDef calls functions and methods with declared parameters and the
// defs with the same parameters in many ways: each call has the same result or the
// same error.
func TestSignatureAsDef(t *testing.T) {
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{signatureModule()} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import asyncio, inspect, itertools, sig

def outcome(f, args, kwargs):
    try:
        r = f(*args, **kwargs)
        if inspect.iscoroutine(r):
            r = runner.run(r)
        return r
    except TypeError as e:
        return str(e)

calls = 0
errors = set()
ns = {}
with asyncio.Runner() as runner:
    for i, text in enumerate(sig.cases):
        exec(f'def f{i}({text}\n): return tuple(locals().values())\n'
             f'async def af{i}({text}\n): return tuple(locals().values())\n', ns)
        params = [p.name for p in inspect.signature(ns[f'f{i}']).parameters.values()]
        body = '(' + ''.join(p + ', ' for p in params) + ')'
        exec(f'class K:\n'
             f'    def m{i}(self, {text}\n): return {body}\n'
             f'    async def am{i}(self, {text}\n): return {body}\n', ns)
        ours, theirs = sig.K(), ns['K']()
        pairs = [(getattr(sig, f'f{i}'), ns[f'f{i}']), (getattr(sig, f'af{i}'), ns[f'af{i}']),
                 (getattr(ours, f'm{i}'), getattr(theirs, f'm{i}')), (getattr(ours, f'am{i}'), getattr(theirs, f'am{i}'))]
        for g, f in pairs:
            want, got = inspect.signature(f), inspect.signature(g)
            assert str(got) == str(want), (text, got, want)
        for n in range(len(params) + 2):
            args = list(range(10, 10 + n))
            for size in range(len(params) + 1):
                for keys in itertools.combinations(params + ['other', 'fourht'], size):
                    kwargs = {key: 'v' + key for key in keys}
                    for g, f in pairs:
                        want, got = outcome(f, args, kwargs), outcome(g, args, kwargs)
                        assert got == want, (g, text, args, kwargs, got, want)
                        if isinstance(got, str):
                            errors.add(got)
                        calls += 1
assert calls > 2000 and len(errors) > 200, (calls, len(errors))
for part in ('missing', 'Did you mean', 'multiple values', 'positional-only', 'keyword-only', 'but'):
    assert any(part in e for e in errors), part

# Names that are not interned, a subclass of str and a name that is none.
class S(str): pass
f = sig.f3
assert f(**{''.join(['a']): 1, S('b'): 2}) == (1, 2)
assert outcome(f, (), {1: 2}) == outcome(ns['f3'], (), {1: 2}) == 'keywords must be strings'
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

func TestSignatureTexts(t *testing.T) {
	double := func(x float64, times *int) (float64, error) {
		if times == nil {
			return 2 * x, nil
		}
		return x * float64(*times), nil
	}
	class := NewClass(ClassDef[int]{
		Name: "Point", Doc: "A point.",
		New: func(t *Thread, args Args) (int, error) {
			var x, y int
			err := args.Unpack("Point", &x, &y)
			return 100*x + y, err
		},
		Methods: map[string]Method[int]{
			"move":  func(t *Thread, v int, args Args) (Object, error) { return t.NewInt(int64(v + args.Len())), nil },
			"plain": func(t *Thread, v int, args Args) (Object, error) { return t.NewInt(int64(v)), nil },
		},
		AsyncMethods: map[string]AsyncMethod[int]{
			"wait": func(t *Thread, v int, args Args) (AsyncWork, error) {
				return func(context.Context) (any, error) { return v, nil }, nil
			},
		},
		Signatures: map[string]string{"__new__": "x, y=7", "move": "dx, /, *, dy=0"},
		Docs:       map[string]string{"move": "Move it.", "wait": "Wait for it."},
	})
	module := NewModule("sig", Members{
		"Point": class,
		"plain": FuncOf("plain", double),
		"double": FuncOf("double", double).Signature("x, *, times=None").
			Doc("Double x.\n\nOr more."),
		"short":  FuncOf("short", func(a, b int) int { return a - b }).Signature("a, b, /"),
		"adoc":   AsyncFuncOf("adoc", double).Doc("Wait.").Signature("x, times=3"),
		"nodoc":  AsyncFuncOf("nodoc", double).Signature("x, times=3"),
		"noargs": Func("noargs", func(t *Thread, args Args) (Object, error) { return t.NewInt(int64(args.Len())), nil }).Signature(""),
	})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	if err := k.Exec(context.Background(), `
import asyncio, inspect, pydoc, sig
assert sig.double.__text_signature__ == '($module, /, x, *, times=None)', sig.double.__text_signature__
assert sig.short.__text_signature__ == '($module, a, b, /)'
assert sig.noargs.__text_signature__ == '($module, /)'
assert sig.double.__doc__ == 'Double x.\n\nOr more.'
assert sig.short.__doc__ == 'Host function implemented in Go.'
assert sig.plain.__doc__ == 'plain(...)\n\nHost function implemented in Go.' and sig.plain.__text_signature__ is None
assert (sig.double(2), sig.double(x=2, times=5), sig.double(3, times=None)) == (4, 10, 6)
assert sig.short(5, 3) == 2 and sig.noargs() == 0
assert (sig.adoc.__doc__, sig.nodoc.__doc__) == ('Wait.', 'Host function implemented in Go.')
assert asyncio.run(sig.adoc(2)) == 6 and asyncio.run(sig.adoc(times=4, x=2)) == 8
assert sig.adoc.__module__ == 'sig' and inspect.iscoroutinefunction(sig.adoc)

P = sig.Point
assert (P.__doc__, P.__text_signature__) == ('A point.', '(x, y=7)'), (P.__doc__, P.__text_signature__)
assert str(inspect.signature(P)) == '(x, y=7)'
assert P(1).plain() == 107 and P(y=2, x=3).plain() == 302
assert (P.move.__doc__, P.move.__text_signature__) == ('Move it.', '($self, dx, /, *, dy=0)')
assert str(inspect.signature(P(1).move)) == '(dx, /, *, dy=0)'
assert P(1).move(4) == 109
assert P.wait.__doc__ == 'Wait for it.' and asyncio.run(P(1).wait(1, 2, x=3)) == 107
for args, text in [((), "Point.__new__() missing 1 required positional argument: 'x'"),
                   ((1, 2, 3), 'Point.__new__() takes from 2 to 3 positional arguments but 4 were given')]:
    try:
        P(*args)
    except TypeError as e:
        assert str(e) == text, e
    else:
        assert False
help = pydoc.plain(pydoc.render_doc(sig))
for text in ('double(x, *, times=None)', 'class Point(', 'Point(x, y=7)', 'move(self, dx, /, *, dy=0)'):
    assert text in help, (text, help)

# The parts of a coroutine function that a program reaches give no call with too
# few arguments.
new = [v for v in sig.adoc.__globals__.values() if type(v) is type(len)][0]
for args, kwargs in [((), {}), ((1,), {}), ((1, 2, 3), {}), ((1,), {'times': 2})]:
    async def call():
        return await new(args, kwargs)
    try:
        asyncio.run(call())
    except TypeError as e:
        assert str(e) == 'host function adoc() did not get its declared parameters', e
    else:
        assert False
`); err != nil {
		t.Fatal(err, asyncTraceback(err))
	}
}

// TestSignatureInterpreters checks that interpreters that run at once share a
// declaration, but no object.
func TestSignatureInterpreters(t *testing.T) {
	module := signatureModule()
	errs := make(chan error)
	const n = 4
	for range n {
		go func() {
			errs <- func() error {
				interp, err := tryStartTestInterpreter(func(o *Options) { o.Modules = []*Module{module} })
				if err != nil {
					return err
				}
				defer interp.Close()
				return interp.Exec(context.Background(), `
import sig
for i in range(300):
    assert sig.f10(1, d=i) == (1, 2, 3, i, 5)
    assert sig.K().m11(1) == (1, None, (1, 'x', -2.5), b'\x00')
    try:
        sig.f10(1, e=i)
    except TypeError as e:
        assert str(e) == "f10() missing 1 required keyword-only argument: 'd'"
`)
			}()
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestSignaturePanics(t *testing.T) {
	two := FuncOf("two", func(ctx context.Context, a, b int) int { return a + b })
	rest := FuncOf("rest", func(a ...int) int { return len(a) })
	class := func(signatures, docs map[string]string) func() {
		return func() {
			NewClass(ClassDef[int]{
				Name:       "C",
				Methods:    map[string]Method[int]{"m": func(*Thread, int, Args) (Object, error) { return None, nil }},
				Signatures: signatures, Docs: docs,
			})
		}
	}
	sig := func(params string) func() { return func() { two.Signature(params) } }
	for _, c := range []struct {
		f    func()
		want string
	}{
		{sig("a"), "declares 1 parameters, but the Go function has 2"},
		{func() { rest.Signature("a") }, "the Go function is variadic"},
		{sig("a, b"), ""},
		{sig("a, *args"), "*args and **kwargs are not supported"},
		{sig("a, **kwargs"), "*args and **kwargs are not supported"},
		{sig("a: int, b"), "parameter a has an annotation"},
		{sig("a, a"), "there twice"},
		{sig("a, __debug__"), "is not possible"},
		{sig("a, b=len"), "the default value of b is not a literal"},
		{sig("a, b=f'x'"), "the default value of b is not a literal"},
		{sig("a, b=-'x'"), "the default value of b is not a literal"},
		{sig("a, b=[]"), "the default value of b is not a literal"},
		{sig("a, b='''x\ny'''"), "has more than one line"},
		{sig("a=1, b"), "parameter without a default follows parameter with a default"},
		{sig("a, if"), "invalid syntax"},
		{sig("a, b): pass\ndef g("), "it is not the parameters of a def"},
		{sig("a) -> (b"), "it is not the parameters of a def"},
		{sig("a, b): return 1 #"), "unmatched ')'"},
		{sig("a, b\x00"), "never closed"},
		{class(map[string]string{"m": "a, b=1"}, map[string]string{"m": "Doc"}), ""},
		{class(map[string]string{"m": "self"}, nil), "self is not one of the declared parameters"},
		{class(map[string]string{"n": "a"}, nil), "Signatures has n, which is no method"},
		{class(map[string]string{"m": "a,,"}, nil), "NewClass C: signature of m"},
		{class(map[string]string{"__new__": "a"}, nil), "the class has no New"},
		{class(nil, map[string]string{"n": "a"}), "Docs has n, which is no method"},
		{func() { NewErrorType("NotFound", nil) }, "is not of the form module.Name"},
		{func() { NewErrorType("a..NotFound", nil) }, "is not of the form module.Name"},
		{func() { NewErrorType("a.b c", nil) }, "is not of the form module.Name"},
	} {
		func() {
			defer func() {
				r := recover()
				if got := fmt.Sprint(r); r == nil && c.want != "" || r != nil && (c.want == "" || !strings.Contains(got, c.want)) {
					t.Errorf("panic %v, want %q", r, c.want)
				}
			}()
			c.f()
		}()
	}
	if two.params != nil {
		t.Error("Signature changed its receiver")
	}
}

// BenchmarkSignature measures calls of a function without and with declared
// parameters, as BenchmarkHostFunctionPythonLoop does.
func BenchmarkSignature(b *testing.B) {
	add := func(t *Thread, args Args) (Object, error) {
		var x, y int
		if err := args.Unpack("add", &x, &y); err != nil {
			return Object{}, err
		}
		return t.NewInt(int64(x + y)), nil
	}
	goAdd := func(x, y int) int { return x + y }
	const params = "x, y=2"
	module := NewModule("bench", Members{
		"plain": Func("plain", add), "declared": Func("declared", add).Signature(params),
		"plainof": FuncOf("plainof", goAdd), "declaredof": FuncOf("declaredof", goAdd).Signature(params),
	})
	for _, call := range []string{"plain(1, 2)", "declared(1, 2)", "declared(1, y=2)", "declared(1)", "plainof(1, 2)", "declaredof(1, 2)", "declaredof(1, y=2)"} {
		b.Run(call, func(b *testing.B) {
			it := startTestInterpreter(b, func(o *Options) { o.Modules = []*Module{module} })
			defer closeTestInterpreter(b, it)
			if err := it.Exec(context.Background(), "from bench import *"); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			if err := it.Exec(context.Background(), fmt.Sprintf("for _ in range(%d): %s", b.N, call)); err != nil {
				b.Fatal(err)
			}
		})
	}
}
