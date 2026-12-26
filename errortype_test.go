package orochi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

var (
	testNotFound = NewErrorType("errs.NotFound", LookupError)
	testDeeper   = NewErrorType("errs.sub.Deeper", testNotFound)
	testPlain    = NewErrorType("errs.Plain", nil)
	testHidden   = NewErrorType("errs.Hidden", ValueError)
)

// errorTypeCases are errors that a function returns, with the class and the
// arguments of the exception that Python code gets.
var errorTypeCases = []struct {
	err       error
	typ, args string
}{
	{ValueError.Errorf("not %d", 3), "ValueError", "('not 3',)"},
	{KeyError.Errorf("k"), "KeyError", "('k',)"},
	{OSError.Errorf("no disk"), "OSError", "('no disk',)"},
	{ValueError, "ValueError", "()"},
	{testNotFound, "errs.NotFound", "()"},
	{testNotFound.Errorf("no %s", "x"), "errs.NotFound", "('no x',)"},
	{testDeeper.Errorf(""), "errs.Deeper", "('',)"},
	{testHidden.Errorf("h"), "ValueError", "('h',)"},
	{testPlain.Errorf("p: %w", fs.ErrNotExist), "errs.Plain", "('p: file does not exist',)"},
	{fmt.Errorf("get: %w", testNotFound.Errorf("no y")), "errs.NotFound", "('get: no y',)"},
	{fmt.Errorf("get: %w", KeyError), "KeyError", "('get: KeyError',)"},
	{errors.Join(errors.New("a"), IndexError.Errorf("b")), "IndexError", `('a\nb',)`},
	{ValueError.Errorf("outer: %w", KeyError.Errorf("inner")), "ValueError", "('outer: inner',)"},
	{errors.New("other"), "RuntimeError", "('other',)"},
	{(*ErrorType)(nil), "RuntimeError", "('Go code returned an error of nil ErrorType',)"},
	{(&ErrorType{}).Errorf("x"), "RuntimeError", "('Go code returned an error of an ErrorType that NewErrorType did not make',)"},
}

func TestErrorTypes(t *testing.T) {
	fail := func(i int) (int, error) { return 0, errorTypeCases[i].err }
	class := NewClass(ClassDef[int]{
		Name: "Fails",
		New: func(t *Thread, args Args) (int, error) {
			var i int
			if err := args.Unpack("Fails", &i); err != nil {
				return 0, err
			}
			if i < 0 {
				return 0, errorTypeCases[-i-1].err
			}
			return i, nil
		},
		Attrs: map[string]Attr[int]{"attr": {
			Get: func(_ *Thread, i int) (Object, error) { return Object{}, errorTypeCases[i].err },
			Set: func(_ *Thread, i int, _ Object) error { return errorTypeCases[i].err },
		}},
		Methods: map[string]Method[int]{"method": func(_ *Thread, i int, _ Args) (Object, error) { return Object{}, errorTypeCases[i].err }},
		AsyncMethods: map[string]AsyncMethod[int]{"start": func(_ *Thread, i int, _ Args) (AsyncWork, error) {
			return nil, errorTypeCases[i].err
		}},
		Repr: func(_ *Thread, i int) (string, error) { return "", errorTypeCases[i].err },
	})
	cases := make([][2]string, len(errorTypeCases))
	for i, c := range errorTypeCases {
		cases[i] = [2]string{c.typ, c.args}
	}
	module := NewModule("errs", Members{
		"NotFound": testNotFound, "Deeper": testDeeper, "Plain": testPlain, "Value": ValueError,
		"cases": cases,
		"func":  FuncOf("func", fail),
		"work":  AsyncFuncOf("work", fail),
		"Fails": class,
		"check": Func("check", func(t *Thread, args Args) (Object, error) {
			typ, err := testNotFound.Type(t)
			if err != nil {
				return Object{}, err
			}
			ok, err := t.IsInstance(args.Arg(0), typ)
			return t.NewBool(ok), err
		}),
		"float": Func("float", func(t *Thread, args Args) (Object, error) { return t.NewFloat(0.5), nil }),
	})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	err := k.Exec(context.Background(), `
import asyncio, builtins, errs, pickle

assert errs.Value is ValueError
assert errs.NotFound.__mro__[1:3] == (LookupError, Exception)
assert (errs.NotFound.__name__, errs.NotFound.__qualname__, errs.NotFound.__module__) == ('NotFound', 'NotFound', 'errs')
assert errs.Deeper.__base__ is errs.NotFound and errs.Deeper.__module__ == 'errs.sub'
assert errs.Plain.__base__ is Exception
assert pickle.loads(pickle.dumps(errs.NotFound('x'))).args == ('x',)

def fails(f, *args):
    try:
        f(*args)
    except Exception as e:
        return e
    assert False, (f, args)

ways = {
    'host function': errs.func,
    'host function work': lambda i: asyncio.run(errs.work(i)),
    'errs.Fails New': lambda i: errs.Fails(-i - 1),
    'errs.Fails.attr getter': lambda i: errs.Fails(i).attr,
    'errs.Fails.attr setter': lambda i: setattr(errs.Fails(i), 'attr', 1),
    'errs.Fails.method': lambda i: errs.Fails(i).method(),
    'errs.Fails.start': lambda i: asyncio.run(errs.Fails(i).start()),
    'errs.Fails Repr': lambda i: repr(errs.Fails(i)),
}
for i, (name, args) in enumerate(errs.cases):
    module, _, name = name.rpartition('.')
    typ = getattr(errs if module else builtins, name)
    for what, f in ways.items():
        e = fails(f, i)
        # The one that is no member of the module is raised all the same.
        got = type(e).__base__ if type(e).__name__ == 'Hidden' else type(e)
        assert got is typ, (i, what, e)
        assert repr(e.args) == args.replace('Go code', what), (i, what, e.args)

assert errs.check(errs.NotFound()) is True and errs.check(errs.Deeper()) is True and errs.check(KeyError()) is False
assert errs.float() == 0.5

# The exception that is handled becomes the context of the new one.
try:
    try:
        1 / 0
    finally:
        errs.func(0)
except ValueError as e:
    assert type(e.__context__) is ZeroDivisionError
errs.func(5)
`)
	var exc *Exception
	if !errors.As(err, &exc) || exc.Type != "NotFound" || exc.Message != "no x" {
		t.Fatal(err, asyncTraceback(err))
	}
}

func TestErrorTypeIs(t *testing.T) {
	err := fmt.Errorf("get: %w", testDeeper.Errorf("no %w", fs.ErrNotExist))
	for _, target := range []error{testDeeper, testNotFound, LookupError, fs.ErrNotExist} {
		if !errors.Is(err, target) {
			t.Errorf("%v is not %v", err, target)
		}
	}
	for _, target := range []error{testPlain, KeyError, ValueError, (*ErrorType)(nil), fs.ErrExist} {
		if errors.Is(err, target) {
			t.Errorf("%v is %v", err, target)
		}
	}
	if !errors.Is(FileNotFoundError, OSError) || errors.Is(OSError, FileNotFoundError) {
		t.Error("the types themselves do not derive as they should")
	}
	if got := err.Error(); got != "get: no file does not exist" {
		t.Errorf("text %q", got)
	}
}

// TestErrorTypeBases compares the bases of the built-in ErrorTypes with those of the
// classes.
func TestErrorTypeBases(t *testing.T) {
	all := []*ErrorType{ArithmeticError, AttributeError, BufferError, ConnectionError, EOFError, FileExistsError,
		FileNotFoundError, IndexError, KeyError, LookupError, NotImplementedError, OSError, OverflowError,
		PermissionError, RuntimeError, TimeoutError, TypeError, ValueError, ZeroDivisionError}
	k := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, k)
	err := k.Run(context.Background(), func(t2 *Thread) error {
		for _, e := range all {
			typ, err := e.Type(t2)
			if err != nil {
				return err
			}
			want := "Exception"
			if e.base != nil {
				want = e.base.name
			}
			base, err := t2.Attr(typ, "__base__")
			if err != nil {
				return err
			}
			got, err := t2.Attr(base, "__name__")
			if err != nil {
				return err
			}
			if s, _ := t2.String(got); s != want {
				t.Errorf("%s derives from %s, not %s", e.name, s, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestErrorTypeInterrupt checks that the interrupt of a Run comes instead of an
// error of an ErrorType, as instead of a RuntimeError.
func TestErrorTypeInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	module := NewModule("errs", Members{"wait": Func("wait", func(t *Thread, _ Args) (Object, error) {
		cancel()
		<-t.Context().Done()
		return Object{}, TimeoutError.Errorf("%w", t.Context().Err())
	})})
	k := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{module} })
	defer closeTestInterpreter(t, k)
	err := k.Exec(ctx, "import errs\ntry:\n    errs.wait()\nexcept TimeoutError:\n    print('caught')\n")
	if !errors.Is(err, context.Canceled) || k.stdout.Len() != 0 {
		t.Fatalf("error %v, output %q", err, k.stdout.String())
	}
}
