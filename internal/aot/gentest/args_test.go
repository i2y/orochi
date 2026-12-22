package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// argsProgram calls the functions of the module args with every number of
// arguments by position and every set of names, as a call instruction, as
// f(*a, **k) and from Go (functools.partial, map).
const argsProgram = `
import functools, itertools, sys, traceback
import args

def show(what, call):
    try:
        r = call()
    except Exception as e:
        r = type(e).__name__ + ': ' + str(e)
    print(what, r, type(r).__name__)

values = [7, 8, 9, 10, 11]
names = ['a', 'b', 'c', 'd', 'e', 'z']
funcs = ['plain', 'posonly', 'kwonly', 'rest', 'rest_b', 'count', 'kwrest', 'same_name']
funcs += [f'kinds_{k}' for k in 'abcde'] + [f'every_{k}' for k in ('a', 'b', 'c', 'd', 'e', 'args', 'kw')]
callers_of = lambda *prefixes: [n for n in dir(args) if n.startswith(prefixes) and n not in funcs]
shapes = [(n, ks) for n in range(5) for k in range(4) for ks in itertools.combinations(names, k)]
for name in funcs:
    f = getattr(args, name)
    for n, ks in shapes:
        a = values[:n]
        kw = {k: 20 + i for i, k in enumerate(reversed(ks))}
        text = ', '.join([str(v) for v in a] + [f'{k}={v}' for k, v in kw.items()])
        call = eval(f'lambda f: f({text})')
        for i in range(5):
            show(f'{name}({text})', lambda: call(f))
        show(f'{name} ex {text}', lambda: f(*a, **kw))
        show(f'{name} go {text}', lambda: functools.partial(f, *a, **kw)())

class S(str):
    def __eq__(self, other):
        print('eq', str(self), other)
        return str(self) == other
    def __hash__(self):
        return hash(str(self))

for name in funcs:
    f = getattr(args, name)
    for ks in ({S('b'): 5}, {S('q'): 5}, {'b': 5, S('c'): 6}, {1: 2}):
        show(f'{name} {ks}', lambda: f(1, **ks))
    big = 2 ** 63
    for a in ((big,), (1, big), (1.5,), (True,), (None, None), ('x', 2)):
        for i in range(3):
            show(f'{name} {a}', lambda: f(*a))
            show(f'{name} {a}', lambda: f(a[0]))
            show(f'{name} {a}', lambda: f(a[0], c=a[-1]))
    show(name, lambda: list(map(f, [1, 2, 3])))
    show(name, lambda: list(map(f, [1, 2.5, 3], [True, 5, 6])))

p = args.Private()
for i in range(4):
    show('private', lambda: (p.meth(9), p.meth(9, 1), p.meth(_Private__x=3), p.meth(1, _Private__y=big)))
    show('private', lambda: p.meth(1, __y=2))
    show('private static', lambda: (p.stat(9), p.stat(9, _Private__y=1), args.Private.stat(3)))

def callers():
    for i in range(3):
        for x in (1, 5, 2 ** 62, True, 1.5):
            for name in ('plain_1', 'plain_2', 'plain_c', 'plain_cba', 'plain_ba', 'posonly_1', 'kwonly_c', 'missing', 'too_many',
                         'twice', 'unknown', 'by_position', 'look_all'):
                show(f'{name}({x})', lambda: getattr(args, name)(x))
            for name in callers_of('kinds_'):
                show(f'{name}({x})', lambda: getattr(args, name)(x))
            for y in (None, 2.5, 'y'):
                for name in callers_of('rest_', 'count_', 'kwrest_', 'same_name_'):
                    show(f'{name}({x}, {y})', lambda: getattr(args, name)(x, y))
                for name in callers_of('every_'):
                    show(f'{name}({x}, {y})', lambda: getattr(args, name)(x, 1.5, y))
        for x in (3, 2**31, -2**32, 2**61, 2**62):
            show(f'live({x})', lambda: args.live(x))
        show('recurse', lambda: (args.recurse(10), args.recurse(10, 5), args.recurse(10, step=3), args.recurse(step=2, n=9)))
        try:
            args.raises(0, at=4)
        except ZeroDivisionError:
            traceback.print_exc(file=sys.stdout)

callers()
print(args.kwrest_0(1, 2) is args.kwrest_0(1, 2), list(args.kwrest_bac(1, 2)), args.rest_0(1, 2) is ())

# The defaults of a function can be replaced at any time.
for defaults in (None, (), (4,), (4, 5), (4.5, 5), (None, 'x'), (1, 2, 3), (1, 2, 3, 4), (big, 1)):
    args.plain.__defaults__ = args.posonly.__defaults__ = defaults
    print('defaults', defaults)
    callers()
    for i in range(3):
        show('plain', lambda: args.plain(1))
        show('plain', lambda: args.plain(1, c=2))
        show('plain', lambda: args.plain())
for kwdefaults in (None, {}, {'b': 5}, {'b': 5.5}, {'c': 1, 'b': 2}, {1: 2, 'b': 7}, {S('b'): 8}, {'b': 5, 'd': 1.5, 'e': None, 'step': 2, 'at': 1}):
    for f in (args.kwonly, args.every_d, args.every_e, args.every_args, args.recurse, args.raises):
        f.__kwdefaults__ = kwdefaults
    print('kwdefaults', kwdefaults)
    for i in range(2):
        show('kwonly_c', lambda: args.kwonly_c(2))
        show('kwonly', lambda: args.kwonly(2, c=3))
        for name in callers_of('every_'):
            show(name, lambda: getattr(args, name)(2, 1.5, None))
        show('recurse', lambda: args.recurse(3))
        show('raises', lambda: args.raises(1))
args.count.__defaults__ = (1, 2)
show('count', lambda: (args.count(), args.count_all(1, 2)))
`

// TestArguments compares the calls of the module args in compiled and
// interpreted code.
func TestArguments(t *testing.T) {
	_, c := kernelCompare(t, argsProgram)
	mods, reports := pickCorpus(t)
	// These calls raise, or have a shape that no compiled code has.
	rejected := map[string]bool{"missing": true, "too_many": true, "twice": true, "unknown": true, "by_position": true,
		"kwrest_ex": true, "peek": true, "look": true, "look_all": true}
	for i, m := range mods {
		if m.Name != gentest.ArgsModule {
			continue
		}
		for _, v := range reports[i].Verdicts {
			if v.Accepted == rejected[v.QualName] {
				t.Errorf("%s: accepted %t: %s: %s", v.QualName, v.Accepted, v.Reason, v.Message)
			}
			if v.Accepted && c.entries[funcIndex(m.Name+"."+v.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", v.QualName)
			}
		}
	}
}

// nestProgram calls the functions of the module nest, which stop at each depth
// before and after the calls that they make.
const nestProgram = `
import gc, traceback
import nest

def show(what, call):
    try:
        r = call()
    except Exception as e:
        r = type(e).__name__, str(e), [(f.name, f.lineno) for f in traceback.extract_tb(e.__traceback__)[1:]]
    print(what, r)

def calls(what):
    for name in sorted(vars(nest)):
        f = getattr(nest, name)
        if name.startswith('mid_'):
            for a in range(3):
                show((what, name, a), lambda: (f(a), f(a, 60), f(a, c=61), f(c=62, a=a), f(a, c=63, b=64)))
        elif name.startswith('out_'):
            for a in range(3):
                for c in range(3):
                    show((what, name, a, c), lambda: (f(a, c=c), f(a, 600, c=c), f(a, 600, 601, 602, c=c), f(d=603, a=a, c=c)))
                    show((what, name, a, c), lambda: (f(a, z=604, c=c, b=605), f(a, 600, 601, c=c, y=606), f(b=607, c=c, a=a)))

original = dict(vars(nest))
calls('as they are')
show('needs', lambda: nest.needs(1, c=2, b=3))

def collect():
    gc.collect()
    return 0

nest.tick = collect
calls('collecting')
nest.tick = original['tick']
# Functions with other parameters under the names: the interpreter makes these
# calls, some of which miss arguments.
def python(a=30, b=31, *args, c=32, **kw):
    return 'python', a, b, args, c, kw
for other in (nest.needs, nest.many, nest.out_pos, nest.out_rest_ll, python):
    for name in ('pos', 'key', 'rest', 'kwrest'):
        setattr(nest, name, other)
    if other in (nest.out_pos, nest.out_rest_ll):
        # Not in a circle.
        nest.mid_pos = nest.mid_rest_l = nest.many
    calls(other.__name__)
    vars(nest).update(original)
`

// TestNestedArguments checks that a call that binds its arguments, to
// parameters with defaults, by keywords, or to *args and **kwargs, inside
// another such call takes none of the arguments of that one: aotArgs gives
// them the same buffer.
func TestNestedArguments(t *testing.T) {
	_, c := kernelCompare(t, nestProgram)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.NestModule {
			continue
		}
		for _, v := range reports[i].Verdicts {
			if !v.Accepted {
				t.Errorf("%s is rejected: %s: %s", v.QualName, v.Reason, v.Message)
			} else if c.entries[funcIndex(m.Name+"."+v.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", v.QualName)
			}
		}
	}
}

// sitesProgram calls the functions of the module sites with arguments of all
// kinds: of the types that the calls in the module have, and of others.
const sitesProgram = `
import itertools, sys, traceback
import sites

class I(int):
    def __sub__(self, other):
        return I(int(self) - other)
    def __mul__(self, other):
        return ('I', int(self), other)

class F(float):
    pass

class L(list):
    pass

def show(what, call):
    try:
        r = call()
    except Exception as e:
        tb = [(f.name, f.lineno) for f in traceback.extract_tb(e.__traceback__)]
        print(what, type(e).__name__, e, tb[-4:])
    else:
        print(what, repr(r), type(r).__name__)

values = [0, 1, 6, -3, True, False, 2**63 - 1, -2**63, 2**64, 0.0, -0.0, 2.5, float('inf'), float('nan'), None, 'a', b'b',
          (), (1, 2), [], [1, 2], [1, 2.5, True], [2**63 - 1, 1], [1, 'a'], {1: 2}, {3}, range(4), 1j, I(5), F(1.5), L([1, 2]), ...]
sys.setrecursionlimit(200)
for name in ('fib', 'even', 'odd', 'scale', 'shift', 'total', 'same', 'is_none', 'only_default', 'through'):
    f = getattr(sites, name)
    for x in values:
        if name == 'fib' and isinstance(x, (int, float)) and x > 30:
            continue
        # Twice, for the second call of a site can go another way.
        for _ in range(2):
            show(f'{name}({x!r:.40})', lambda: f(x))
for x, y in itertools.product(values, values):
    show(f'scale({x!r:.40}, {y!r:.40})', lambda: sites.scale(x, y))
    show(f'shift({x!r:.40}, by={y!r:.40})', lambda: sites.shift(x, by=y))
    show(f'clamp({x!r:.40}, {y!r:.40})', lambda: sites.clamp(x, low=y, high=3))
print(sites.run())
# A default of another type than the guess.
sites.only_default.__defaults__ = ('ab',)
sites.scale.__defaults__ = (3,)
show('only_default', sites.only_default)
show('shift', lambda: sites.shift(1.5))
print(sites.run())
# A function of another type of result.
sites.fib = lambda n: 'x' * n
show('run', sites.run)
show('through', lambda: sites.through(3))
`

// TestCallSites compares the functions of the module sites, whose parameters
// have the types of the calls in the module, in compiled and interpreted code.
func TestCallSites(t *testing.T) {
	_, c := kernelCompare(t, sitesProgram)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.SitesModule {
			continue
		}
		for _, v := range reports[i].Verdicts {
			if v.Accepted && c.entries[funcIndex(m.Name+"."+v.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", v.QualName)
			}
		}
	}
}
