package randgen

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Sites returns the program of a seed for the caches of instructions: loops
// whose instructions meet the same objects many times, and that change these
// objects, their classes, functions, modules and globals at a random step,
// before the instruction or while it runs (in a method, a property,
// __getattr__, a generator that it calls). What an instruction has learned
// then no longer holds. The programs run in every Python, for a comparison of
// interpreters.
func Sites(seed uint64) string {
	g := &sitesGen{r: newRNG(seed ^ 0x51735c0de), b: &strings.Builder{}}
	fmt.Fprintf(g.b, "# sites %d\n%s", seed, sitesHead)
	for g.k = range 6 + g.r.intn(8) {
		g.block()
	}
	return g.b.String()
}

type sitesGen struct {
	r *rng
	b *strings.Builder
	k int // the number of the block, which ends its names
}

const sitesHead = `import builtins

# A program that was interrupted leaves its changes to the next one in the same
# interpreter, which imports with them.
REAL = getattr(builtins, "_real", None) or {name: getattr(builtins, name) for name in ("len", "abs", "str", "max", "type", "isinstance", "repr", "ord")}
builtins._real = REAL
for name in REAL:
    setattr(builtins, name, REAL[name])

import gc
import sys
import types
from rt import emit, switch

SPACE = globals()
size = len
FRAMES = []


class Key(str):
    pass


def restore(setattr=setattr, delattr=delattr):
    for name, value in REAL.items():
        SPACE.pop(name, None)
        setattr(builtins, name, value)
    for name in [name for name in vars(builtins) if name[:3] == "GV_"]:
        delattr(builtins, name)


restore()
switch(False)


def limit(f, *args):
    """What f returns, or that it has reached the recursion limit: the depth is
    not the same in every Python."""
    try:
        return f(*args)
    except RecursionError:
        return "limit"


def frame():
    """The locals of the last frame that was kept, which has ended."""
    f = FRAMES.pop()
    return f.f_code.co_name, sorted((k, v) for k, v in f.f_locals.items() if k != "self"), f.f_lineno - f.f_code.co_firstlineno, f.f_back is None


def note(log, e, type=type, str=str):
    log.append(type(e).__name__ + ": " + str(e))


class Hook:
    """Runs a change at one of its calls, or at every so many of them."""

    def __init__(self, change, at, every):
        self.change, self.at, self.every, self.n, self.args, self.busy, self.left = change, at, every, 0, None, False, 9

    def __call__(self):
        self.n += 1
        if self.args is not None and not self.busy and self.left and (self.n == self.at or self.every and self.n % self.every == 0):
            self.busy = True
            self.left -= 1  # a list that grows in a loop over it has an end
            try:
                self.change(*self.args)
            except Exception as e:
                note(self.args[2], e)
            finally:
                self.busy = False
`

// siteClasses are the classes of a block, by how their instances hold
// attributes: @A is a subclass of @Base.
var siteClasses = []string{
	`class @A(@Base):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base):
    def __init__(self, a=1):
        self.b = 2
        if a != 1:
            self.d = 4
        self.a = a
`,
	`class @A(@Base):
    __slots__ = ("a", "b")
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base):
    __slots__ = ("a", "b", "__dict__")
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base):
    a = 1
    b = 2
    def __init__(self, a=1):
        pass
`,
	`class @A(@Base):
    def __init__(self, a=1):
        for z in range(40):
            setattr(self, "z" + str(z), z)
        self.a = a
        self.b = 2
`,
	`class @A(@Base, dict):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base, int):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base, Exception):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @Meta(type):
    c2 = "of the metaclass"
    def cm(cls, x=0):
        return ("cm", x)
class @A(@Base, metaclass=@Meta):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
`,
	`class @A(@Base):
    def __init__(self, a=1):
        self.a = a
        self.b = 2
    def __getattr__(self, name):
        @hook()
        if name[0] == "_":
            raise AttributeError(name)
        return ("getattr", name)
`,
	`class @A(@Base):
    def __init__(self, a=1):
        vars(self).update(a=a, b=2)
`,
}

const siteBody = `    c = "of the class"
    k = 10
    def m(self, x=0):
        @hook()
        return ("m", x)
    def deep(self, x=0):
        return self.m(x), self.k
    def ex(self, x):
        @hook()
        return ("ex", x)
    def fine(self, x, y=5, *, z=6):
        @hook()
        return (x, y, z)
    @property
    def p(self):
        @hook()
        return "property"
    @staticmethod
    def st(x=0):
        return ("static", x)
    @classmethod
    def cl(cls, x=0):
        return (cls.__name__, x)
`

// siteRest is what else a block has: another class, functions, a module,
// globals, a generator.
const siteRest = `class @B(@Base):
    c = "of B"
    def __init__(self, a=1):
        self.a = "B"
        self.b = "B2"
        self.e = 5
    def m(self, x=0):
        @hook()
        return ("m of B", x)
    def ex(self, x):
        return ("ex of B", x)
    p = 77
class @C(@Base):
    __slots__ = ("a", "b", "e")
    c = "of C"
    def __init__(self, a=1):
        self.a = "C"
        self.e = 6
    def m(self, x=0):
        return ("m of C", x)
    def ex(self, x):
        return ("ex of C", x)
class @D(@A):
    k = 13
    def ex(self, x):
        return ("ex of D", x)
class @V:
    def __init__(self):
        self.of = "V"
@A.v = @V()
@B.v = @A.v
@mod = types.ModuleType("mod")
exec("x = 1\ndef f(a=0): return ('mod.f', a)\ndef g(a=0): return ('mod.g', a, x)", @mod.__dict__)
del @mod.__dict__["__builtins__"]
@GV = 3
@seq = [4, 5, 6]
def @f(a, b=2):
    @hook()
    return (a, b)
def @g(a, b=2):
    c = a, b, @GV
    return ("g",) + c
def @one(a):
    @hook()
    return ("one", a)
def @two(a, b):
    @hook()
    return ("two", a, b)
def @kw(a, *, z=6):
    @hook()
    return ("kw", a, z)
def @dive(n, o):
    if n:
        return @dive(n - 1, o)
    return o.m(n), @one(n), @kw(n)
def @endless(o, n):
    return @endless(o, @h() and n)
class @Init:
    def __init__(self, a):
        @hook()
        self.a = a
class @Held:
    def __init__(self, a):
        b = a, "local"
        FRAMES.append(sys._getframe())
        self.a = a
def @held(a):
    b = a, "local of held"
    FRAMES.append(sys._getframe())
    return a
@do = list.append
@pairs = enumerate
@table = {1: 2, "a": 3}
def @h():
    return @GV
def @gen(o):
    for j in range(3):
        @hook()
        yield j, o.a
def @live(o):
    n = 0
    while True:
        n += 1
        yield n, o.a, o.m(n), @GV
def @closure(o):
    def inner(x):
        return o.a, x, o.m
    return inner
`

var (
	// siteValues are expressions with the instructions that have caches: o is
	// one of the objects, i the step.
	siteValues = []string{
		"@l.m(i)", "@l.ex(i)", "@l.k", "@L().m(i)", "@L().ex(i)", "[t.m(i) for t in (@l, o)]", "@A.v", "@B.v", "o.v", "[z.v for z in (@A, @B)]",
		"[(t.a, t.b) for t in objs]", "[t.b for t in objs]", "[t.k for t in objs]", "[t.c for t in objs]", "[t.n(i) for t in objs]", "[t.e for t in objs]", "@C().b", "@C(i).e", "@D(i).ex(i)", "@D(i).k", "@D.c", "@C.a", "[z.c for z in (@A, @B, @C)]", "[z.k for z in (@A, @D)]", "(@A.c, @A.k)",
		"[(y, z) for y, z in enumerate(@it)]", "[(y, z) for y, z in zip(@it, @seq)]", "[(y, z) for y, z in @pairs(@it)]", "{y: z for y, z in @pairs(@seq)}", "dict(@pairs(@it))", "next(@pairs(@it))",
		"(@Held(i).a, frame())", "(@Held(i).a, frame())", "(@held(i), frame())", "(@held(@one(i)[1]), frame())", "(@Held(i), @Init(i).a, @Held(i + 1), frame(), frame())",
		"[z for z in @it]", "[z for z in @it]", "[@one(z) for z in @it]", "sum(z for z in @it)", "list(@it)", "[(y, z) for y in @it for z in @it]", "{z: i for z in @it}",
		"@kw(i)", "@kw(i, z=1)", "@kw(a=i)", "@f(b=i, a=1)", "@f(a=i)", "@f(i)", "o.fine(i, z=i, y=1)",
		"@Init(i).a", "@Init(i).a", "[@Init(z).a for z in (1, 2)]", "@Init(@one(i)).a",
		"@dive(i, o)", "@dive(i * 3, o)", "@dive(i % 7 * 31, o)", "@dive(60 + i % 8, o)", "limit(@endless, o, i)", "(limit(@endless, o, i), o.m(i), @one(i))",
		"@do(@seq, i)", "@do(@seq, i)", "(@seq.append(i), @seq[-1])", "@seq.count(4)", "@seq.index(4)", "@table.get(1)", "@table.get(i, 0)", "@table.pop(i, 0)", "@table.copy()", "'a-b'.split('-')", "type(o)", "type(i)", "type(o) is @A",
		"isinstance(o, @A)", "isinstance(i, int)", "ord('a')", "repr(i)", "hash(i)", "len(@table)", "len('abc')", "len(@seq)", "divmod(i, 3)", "@mod.f(i)", "@mod.g(i)", "[@mod.g(z) for z in (1, 2)]", "@mod.g(i)[0]",
		"@one(i)", "@one(i)", "@two(i, 1)", "@two(i, @GV)", "@one(@one(i))", "o.ex(i)", "o.ex(i)", "[t.ex(i) for t in objs]", "@A.ex(o, i)", "[@one(z) for z in (1, 2)]",
		"o.a", "o.a", "o.b", "o.c", "o.k", "o.p", "o.zz", "o.e", "o.m(i)", "o.m(i)", "o.m()", "o.m(x=i)", "o.m(*[i])", "o.m(i, 2)", "o.n(i)", "o.deep(i)",
		"o.fine(i)", "o.fine(i, 1)", "o.fine(i, z=1)", "o.st(i)", "o.cl(i)", "o.f(i)", "(o.a, o.b, o.a)", "[t.a for t in objs]", "[t.m(i) for t in objs]",
		"[t.p for t in objs]", "@A.c", "@A.k", "@A.m(o, i)", "@A.st(i)", "@A.cl(i)", "@A.cm(i)", "@A.c2", "@B.c", "@Base.n(o, i)", "type(o).c", "type(o).m(o, i)", "type(o).__name__", "o.__class__.k",
		"getattr(o, 'a', 0)", "getattr(o, 'zz', 0)", "hasattr(o, 'a')", "hasattr(o, 'e')", "sorted(vars(o).items())[:3]", "len(vars(o))",
		"@f(i)", "@f(i, 1)", "@f(i, b=1)", "@f()", "@f(*(i, 1))", "@g(i)", "@h()", "@h(i)", "[@f(z) for z in (1, 2)]", "@mod.x", "@mod.f(i)", "@mod.g(i)", "@mod.f()", "@mod.zz", "@mod.late", "@GV", "(@GV, @GV)",
		"len(@seq)", "abs(-i)", "abs(o.b)", "len((1, 2))", "max(i, 3)", "str(i)", "@seq[1]", "@seq[-1]", "isinstance(o, @A)", "isinstance(o, @Base)",
		"super(@A, o).n(i)", "super(@A, o).k", "@A().a", "@A(i).a", "@A(i).m(i)", "@B(i).a", "@A(i, 2, 3)", "list(@gen(o))", "[z for z, _ in @gen(o)]", "next(live)", "next(live)[1]", "inner(i)[:2]", "inner(i)[2](i)",
		"(lambda q: (o.a, q))(i)", "o.m.__self__ is o", "o.m.__func__ is @A.m", "(o.a == 1, o.a is o.a)", "o.a if o.b else o.c", "f'{o.a}{o.b}'", "{o.a: i}", "o.a + 1", "[o.a] * 2",
		"[z for z in @seq]", "[z for z in range(3)]", "sum(z for z in (1, 2, @GV))", "eval('o.a')", "bool(o)", "o.__dict__.get('a')",
	}
	// siteKeys are changes of the entries of dicts whose tables stay, and their
	// instructions: they come more often than others, since few steps show a
	// name that has given its place to another one.
	siteKeys = []struct{ change, value string }{
		{"@V.__get__ = lambda self, obj, cls=None: 'got'", "@A.v"},
		{"@V.__get__ = lambda self, obj, cls=None: 'got'", "[z.v for z in (@A, @B)]"},
		{"@V.__get__ = lambda self, obj, cls=None: 'got'", "o.v"},
		{"@A.__setattr__ = lambda self, name, v: object.__setattr__(self, name, ('set', v))", "@A(i).a"},
		{"@A.__setattr__ = lambda self, name, v: object.__setattr__(self, name, ('set', v))", "@A(i).b"},
		{"@A.__setattr__ = lambda self, name, v: object.__setattr__(self, name, ('set', v))", "!o.a = i; log.append(o.a)"},
		{"@A.__setattr__ = lambda self, name, v: None", "!for t in objs: t.b = i; log.append(t.b)"},
		{"o.new1 = i; o.new2 = i", "!o.a = i; o.b = -i; log.append((o.a, o.b))"},
		{"del o.a; o.a = 'last'", "!o.b = i; log.append((o.a, o.b))"},
		{"@l.m = lambda x=0: ('own m of l', x)", "@l.m(i)"},
		{"vars(@l)['ex'] = len", "@l.ex('four')"},
		{"@L.m = @L.ex", "@l.m(i)"},
		{"@L.ex = lambda self, x: ('late ex of L', x)", "@l.ex(i)"},
		{"o.m = lambda x=0: ('own m', x)", "o.m(i)"},
		{"o.m = lambda x=0: ('own m', x)", "[t.m(i) for t in objs]"},
		{"vars(o)['ex'] = len", "o.ex('four')"},
		{"@A.ex = lambda self, x: ('late ex', x)", "o.ex(i)"},
		{"@A.a = property(lambda self: 'a property', lambda self, v: None)", "o.a"},
		{"@A.a = property(lambda self: 'a property', lambda self, v: None)", "(o.b, @A(i).a)"},
		{"SPACE.popitem() if next(reversed(SPACE)) == '@GV' else None; SPACE['zy_@GV'] = 'reused'", "@GV"},
		{"SPACE.popitem() if next(reversed(SPACE)) == '@GV' else None; SPACE['zy_@GV'] = 'reused'", "(@GV, @h())"},
		{"SPACE.popitem() if next(reversed(SPACE)) == '@GV' else None; SPACE['zy_@GV'] = @one; SPACE['zz_@GV'] = @two", "@h()"},
		{"vars(@mod).popitem(); vars(@mod)['q'] = @one", "@mod.g(i)"},
		{"vars(@mod).popitem(); vars(@mod)['q'] = @one", "[@mod.g(z) for z in (1, 2)]"},
		{"vars(@mod).popitem(); vars(@mod).popitem(); vars(@mod)['q'] = @one; vars(@mod)['r'] = @two", "(@mod.f(i), @mod.x)"},
		{"vars(@mod).popitem(); vars(@mod)['q'] = 5", "@mod.g"},
		{"vars(o).popitem(); vars(o)['q'] = 'reused'", "(o.a, o.b)"},
		{"vars(builtins).pop('@GV') if '@GV' in vars(builtins) else setattr(builtins, '@GV', i); SPACE.pop('@GV', None)", "@GV"},
		{"vars(builtins).pop('@GV') if '@GV' in vars(builtins) else setattr(builtins, '@GV', i); SPACE.pop('@GV', None)", "@h()"},
		{"vars(builtins).pop('abs') if 'abs' in vars(builtins) else setattr(builtins, 'abs', @one)", "abs(-i)"},
	}
	siteStatements = []string{
		"for y, z in @table.items(): log.append((y, z))", "for y, z in @table.items(): @hook(); log.append((y, z))", "for y, z in @table.items(): log.append(y); @table[y] = i", "for y, z in vars(o).items(): @hook(); log.append((y, str(z)[:9]))", "for y, (w, z) in enumerate(@table.items()): @hook(); log.append((y, w, z))", "for y, (w, z) in zip(@it, @pairs(@seq)): @hook(); log.append((y, w, z))",
		"it = iter(@table.items()); log.append([(y, z) for y, z in it]); log.append(next(it, 'end'))",
		"for y, z in enumerate(@it): log.append((y, z))", "for y, z in zip(@it, @seq): log.append((y, z))", "for y, z in @pairs(@it): log.append((y, z))", "for y, z in @pairs(@it): log.append((y, z))", "for y, z in @pairs(@seq): @hook(); log.append((y, z))", "for w, y, z in zip(@it, @seq, (1, 2)): log.append((w, y, z))", "for y, z in enumerate(@seq, i): log.append((y, z))",
		"y = enumerate(@seq); log.append([z for z in y]); @seq.append(1); log.append(list(y))", "y = zip(@seq, @it); log.append([z for z, w in y]); @seq.append(1); log.append([z for z, w in y])", "for y, z in enumerate(@seq): log.append(z); @seq.append(z) if size(@seq) < 9 else None", "for y, z in zip(@it, @seq, strict=True): log.append((y, z))", "for y, z in enumerate(range(2**62, 2**63, 2**61), 2**63 - 2): log.append((y, z))",
		"for t in objs: t.a = i", "for t in objs: t.new = i; log.append(t.new)", "for t in objs: t.b = i; log.append(t.b)", "@A.c = i; log.append(@A.c)", "x = @C(i); log.append(x.a); x.b = i; log.append(x.b)", "del o.b; log.append(o.b)",
		"for z in @it: log.append(z)", "for z in @it: log.append(z)", "for z in @it: @hook(); log.append(z)", "for z in @seq: @hook(); log.append(z)", "for z in @it: log.append(@one(z))", "z = 'before'; [log.append(z) for z in @it]; log.append(z)",
		"for z in @seq: log.append(z); @seq.pop() if size(@seq) > 1 else None", "for z in @seq: log.append(z); @seq.append(z) if size(@seq) < 9 else None", "y = iter(@it); log.append(next(y, 'none')); log.append(list(y)); log.append(list(y))", "for z in @it: break", "for z in @it: log.append(z); z = 'own'",
		"o.a = i", "o.b = o.a", "o.a = i; log.append(o.a)", "o.new = i; log.append(o.new)", "o.a += 1", "o.k += 1", "del o.a", "del o.a; o.a = i", "o.e = i; del o.e", "o.a, o.b = o.b, o.a",
		"for z in @seq: log.append(z)", "for z in range(@GV): log.append(z)", "for z in (1, i): log.append(z)", "for t in objs: log.append(t.a)", "for t in objs: t.b = i", "for t in objs: log.append(t.m(i)[0])",
		"SPACE['@GV'] = i; log.append(@GV)", "@mod.x = i; log.append(@mod.x)", "@A.k = i; log.append(o.k)", "x = @A(i); x.a = i; log.append(x.a)", "objs.append(objs.pop(0))",
		"for z, y in @gen(o): log.append(y)", "o.m = o.m", "log.append(o.a); o.a = i; log.append(o.a)", "live = @live(o); next(live); log.append(next(live))",
	}
	// siteChanges are bodies of the function that changes something: o is the
	// object at the step, x another one, i the step.
	siteChanges = []string{
		"@table[i] = 'new'", "@table[1] = i", "@table.pop(1, 0); @table[1] = 'again'", "@table.clear()", "SPACE['@table'] = {i: 1, 'b': 2, None: 3}", "SPACE['@table'] = {'k': 1}", "SPACE['@table'] = types.MappingProxyType({1: 2, 3: 4})", "SPACE['@table'] = type('T', (dict,), {'items': lambda self: ((k, 'of T') for k in self)})({1: 2})",
		"@l.m = lambda x=0: ('own m of l', x)", "@l.k = 21", "@l.other = 1", "vars(@l)['ex'] = len", "vars(@l)", "@L.m = @L.ex", "@L.ex = lambda self, x: ('late ex of L', x)", "del @L.ex", "SPACE['@l'] = @L()", "@V.__get__ = lambda self, obj, cls=None: 'got'", "@V.__get__ = lambda self, obj, cls=None: 'got'; @V.__set__ = lambda self, obj, v: None",
		"SPACE['@pairs'] = lambda v: zip(v, v)", "SPACE['@pairs'] = lambda v: zip(v, v, strict=True)", "SPACE['@pairs'] = lambda v: zip(v, (1, 2), strict=True)", "SPACE['@pairs'] = zip", "SPACE['@pairs'] = lambda v: zip(v, v, v)", "SPACE['@pairs'] = lambda v: [(1, 2), (3, 4)]", "SPACE['@pairs'] = lambda v: ((z, z) for z in v)", "SPACE['@pairs'] = lambda v: enumerate(v, 5)", "SPACE['@pairs'] = lambda v: enumerate(z for z in v)", "SPACE['@pairs'] = lambda v: enumerate(iter(v))", "SPACE['@pairs'] = lambda v: {1: 2, 3: 4}.items()", "SPACE['@pairs'] = lambda v: enumerate('text')", "SPACE['@pairs'] = lambda v: zip('text', v)",
		"objs.append(@C())", "objs.append(@D())", "objs[:] = [@D(), @C(), @B(), @A()]", "o.__class__ = @D", "o.__class__ = @C", "@D.a = property(lambda self: 'a of D')", "@D.m = lambda self, x=0: ('m of D', x)", "del @D.ex", "@D.k = 14", "@D.__bases__ = (@B,)", "@C.b = 5", "@C.a = 6", "@C.a = property(lambda self: 'a of C', lambda self, v: None)", "del @C.ex", "@A.c = property(lambda self: 'c property')", "@A.c = @f", "@A.c = classmethod(lambda cls: 1)", "@B.m = @A.m", "@A.__get__ = lambda self, obj, cls=None: 'got'; @B.c = @A(1)", "type(@A).c = property(lambda cls: 'c of the metaclass') if type(@A) is not REAL['type'] else 0", "type(o).__setattr__ = lambda self, name, v: None", "del o.a; del o.b", "o.b = o.a; del o.a; o.a = i",
		"SPACE['@it'] = [7, 8, 9]", "SPACE['@it'] = (7, 8, 9)", "SPACE['@it'] = range(2, 9, 3)", "SPACE['@it'] = range(3, -4, -2)", "SPACE['@it'] = range(0)", "SPACE['@it'] = ()", "SPACE['@it'] = []", "SPACE['@it'] = {5: 6, 7: 8}", "SPACE['@it'] = {3}", "SPACE['@it'] = 'text'", "SPACE['@it'] = b'by'", "SPACE['@it'] = range(2**62, 2**63, 2**61)", "SPACE['@it'] = range(2**63 - 2, 2**63 + 2)", "SPACE['@it'] = range(2**70, 2**70 + 2)", "SPACE['@it'] = iter([1, 2, 3])", "SPACE['@it'] = iter((1, 2, 3))", "SPACE['@it'] = iter(range(4))", "SPACE['@it'] = map(abs, (-1, -2))", "SPACE['@it'] = (z * 2 for z in (1, 2))", "SPACE['@it'] = type('L', (list,), {})((1, 2))", "SPACE['@it'] = type('T', (tuple,), {'__iter__': lambda s: iter('own')})((1, 2))", "SPACE['@it'] = @seq", "SPACE['@it'] = 5", "SPACE['@it'] = zip((1, 2), (3, 4))", "SPACE['@it'] = enumerate([1, 2])", "SPACE['@it'] = reversed([1, 2, 3])",
		"FRAMES.clear()", "@Held.__init__ = @Init.__init__", "FRAMES.append(sys._getframe(1))", "@held.__code__ = @one.__code__",
		"@kw.__kwdefaults__ = {'z': 'new'}", "@kw.__kwdefaults__['z'] = 'replaced'", "del @kw.__kwdefaults__['z']", "@kw.__kwdefaults__.update(q=1)", "@kw.__kwdefaults__ = None", "@kw.__code__ = (lambda a, *, z=0: ('kw code', z, a)).__code__", "SPACE['@kw'] = @one", "@kw.__kwdefaults__.clear(); @kw.__kwdefaults__['z'] = 'again'",
		"@f.__code__ = (lambda a, b=0: ('code of f', b, a)).__code__", "@f.__defaults__ = ('new default',)", "@A.m.__defaults__ = ('new default',)", "@A.m.__code__ = (lambda self, x=0: ('code of m', x)).__code__",
		"@Init.__init__ = lambda self, a: 5", "@Init.__init__ = lambda self, a: setattr(self, 'a', ('late', a))", "@Init.__init__ = @one", "@Init.__init__.__code__ = (lambda self, a: 'no None').__code__", "@Init.__init__.__code__ = (lambda self, a: None).__code__", "@Init.__new__ = lambda cls, a: @A(a)", "del @Init.__init__", "@Init.a = property(lambda self: 'a of Init')", "SPACE['@Init'] = @A",
		"SPACE['@do'] = list.remove", "SPACE['@do'] = list.count", "SPACE['@do'] = list.extend", "SPACE['@do'] = isinstance", "SPACE['@do'] = list.__contains__", "SPACE['@do'] = lambda s, v: ('do', v)", "SPACE['@do'] = @two", "SPACE['@seq'] = type('L', (list,), {})((1, 2))", "SPACE['@table'] = type('D', (dict,), {'__len__': lambda s: 99, 'get': lambda s, *a: 'own get'})(a=1)", "SPACE['@table'] = {}", "SPACE['@table'] = [1, 2, 3]", "@table.clear()",
		"SPACE['type'] = lambda v: 'own type'", "SPACE['type'] = id if 0 else len", "SPACE['isinstance'] = lambda a, b: 'own isinstance'", "SPACE['isinstance'] = lambda a, b: 0", "SPACE['len'] = repr", "builtins.len = repr", "builtins.type = repr", "builtins.isinstance = lambda a, b: 'patched isinstance'", "SPACE['ord'] = repr", "SPACE['repr'] = ord", "SPACE['@A'] = @B",
		"del @mod.g; @mod.h = 'h'", "del @mod.f; @mod.f = @one", "del @mod.g; @mod.g = @one", "vars(@mod).popitem(); vars(@mod).popitem(); vars(@mod)['q'] = @one; vars(@mod)['r'] = @two", "vars(@mod).popitem(); vars(@mod)['q'] = @one", "vars(@mod).popitem(); @mod.q = @one; @mod.g = @one", "vars(@mod).clear()", "vars(@mod).clear(); vars(@mod).update(g=@one, f=@one, x=5)",
		"old = dict(vars(@mod)); vars(@mod).clear(); vars(@mod).update(old)", "vars(@mod)[7] = 1", "vars(@mod)[7] = 1; del vars(@mod)[7]; @mod.g = @one", "vars(@mod).update({'x': 'updated', 'g': @one})", "del @mod.g; vars(@mod)[''.join(['', 'g'])] = @one", "del @mod.g; vars(@mod)[Key('g')] = @one", "del @mod.f; vars(@mod)[Key('f')] = @one", "del @mod.g; [setattr(@mod, 'y' + str(z), z) for z in range(30)]; @mod.g = @one",
		"SPACE.popitem() if next(reversed(SPACE)) == '@GV' else None; SPACE['zz_@GV'] = i; SPACE['@GV'] = 'last again'", "del SPACE['@GV']; SPACE[''.join(['', '@GV'])] = 'equal key'", "del SPACE['@GV']; SPACE[Key('@GV')] = 'key of a subclass'", "SPACE[Key('k_@GV')] = 1", "SPACE[Key('k_@GV')] = 1; del SPACE['@GV']; SPACE['@GV'] = 'after the key'",
		"old = SPACE.pop('@one'); SPACE['o_@one'] = old", "old = SPACE.pop('@one'); SPACE['@one'] = @two; SPACE['@two'] = old", "SPACE.update(@one=@kw, @GV='updated')", "vars(o)[Key('a')] = 'a key'", "del o.a; vars(o)[Key('a')] = 'a key'",
		"SPACE['@one'] = lambda a: ('other one', a)", "@one.__code__ = (lambda a: ('code', a)).__code__", "SPACE['@one'] = abs", "SPACE['@one'] = o.ex", "SPACE['@one'] = @A", "SPACE['@one'] = @gen", "SPACE['@one'] = lambda *a: a",
		"SPACE['@one'] = lambda a: (lambda: ('cell', a))()", "SPACE['@one'] = @f", "SPACE['@two'] = @A.ex", "SPACE['@two'] = lambda b, a: ('turned', b, a)", "SPACE['@two'] = max", "@two.__code__ = @one.__code__", "@two.__code__ = @f.__code__",
		"@A.ex = @B.ex", "@A.ex = lambda self, x: ('other ex', x)", "@A.ex.__code__ = @B.ex.__code__", "o.ex = lambda x: ('own ex', x)", "@A.ex = staticmethod(@one)", "@A.ex = @one", "del @A.ex", "@Base.ex = lambda self, x: ('ex of the base', x); del @A.ex",
		"SPACE.popitem() if next(reversed(SPACE)) == '@GV' else None; SPACE['zy_@GV'] = 'reused'", "vars(@mod).popitem(); vars(@mod)['new'] = 'reused'", "vars(o).popitem(); vars(o)['new'] = 'reused'", "vars(@mod).popitem(); @mod.g = 'g is back'",
		"vars(builtins).pop('@GV', None) if i % 2 else setattr(builtins, '@GV', i); SPACE.pop('@GV', None)", "vars(builtins).pop('abs', None)", "vars(builtins).pop('len', None)", "builtins.abs = lambda v: 'patched abs'", "builtins.len = lambda v: 'patched len'",
		"o.new1 = i", "o.new1 = i; o.new2 = 2; o.new3 = 3", "for z in range(70): setattr(o, 'w' + str(z), z)", "del o.a", "del o.b", "del o.a; o.a = 'again'", "del o.b; o.b = 'last'",
		"o.__dict__['a'] = 'dict'", "vars(o)['c'] = 'in the dict'", "vars(o).clear()", "o.__dict__ = {'a': 'new dict', 'b': 0}", "o.__dict__ = {}", "vars(o).pop('a')", "d = vars(o); del o.__dict__; d['a'] = 'gone'", "vars(o)",
		"vars(o)[1] = 2", "vars(o).update(zip('stuvwxyz', range(8)))", "o.__dict__ = vars(x)", "x.__dict__ = o.__dict__; o.a = 'shared'",
		"o.__class__ = @B", "x.__class__ = @B", "o.__class__ = @B; o.__class__ = @A", "objs.append(@B())", "objs[0] = @B()", "objs[:] = [@A(9), @B()]", "objs.insert(0, @A(2))", "objs.append(types.SimpleNamespace(a='space', b=1))", "objs.append(@mod); @mod.a = 'module'", "objs.append(3)", "objs.append(@A)",
		"o.m = lambda x=0: ('own m', x)", "o.f = lambda x: ('own f', x)", "o.c = 'own c'", "o.k = 11", "o.p = 5", "o.e = 'e'", "vars(o)['p'] = 'hidden'", "vars(o)['m'] = len",
		"@A.a = 'class a'", "@A.a = property(lambda self: 'a property')", "@A.b = property(lambda self: 'b property', lambda self, v: None)", "@A.zz = 'zz'", "@A.e = 'class e'", "@A.c = 'other c'", "@A.k = 12", "del @A.c", "del @A.m", "del @A.k", "del @A.a", "del @A.p",
		"@A.m = lambda self, x=0: ('other m', x)", "@A.m = staticmethod(lambda x=0: ('static m', x))", "@A.m = classmethod(lambda cls, x=0: ('class m', x))", "@A.m = @B.m", "@A.m = 5", "@A.m = property(lambda self: lambda x=0: ('property m', x))", "@A.p = 'no property'", "@A.p = property(lambda self: 'other property')",
		"@A.st = lambda self, x=0: ('st bound', x)", "@A.f = @f", "@A.f = print", "@A.f = len", "@Base.zz = 'zz of the base'", "@Base.n = lambda self, x=0: ('other n', x)", "@Base.c = 'c of the base'", "del @Base.n",
		"@A.__getattr__ = lambda self, name: ('late', name) if name[0] != '_' else object.__getattribute__(self, name)", "@Base.__getattr__ = lambda self, name: 'late in the base'", "@A.__getattribute__ = lambda self, name: 'all' if name in ('a', 'm', 'zz') else object.__getattribute__(self, name)",
		"@A.__setattr__ = lambda self, name, v: object.__setattr__(self, name, ('set', v))", "@A.__setattr__ = lambda self, name, v: None", "@A.__delattr__ = lambda self, name: None", "del @A.__getattr__", "@A.__bases__ = (@Other,)", "@A.__bases__ = (@Other, @Base)", "@A.__name__ = 'Renamed'",
		"@A.__init__ = lambda self, a=0: object.__setattr__(self, 'a', ('init', a))", "@A.__new__ = lambda cls, *a: @B()", "del @A.__init__", "@A.__bool__ = lambda self: False", "@A.__len__ = lambda self: 0", "@A.__call__ = lambda self: 1",
		"SPACE['@GV'] = 'other'", "SPACE['@GV'] = 4", "del SPACE['@GV']", "SPACE.pop('@GV'); SPACE['@GV'] = 5", "SPACE.update({'n' + str(z) + '_@GV': z for z in range(50)})", "builtins.@GV = 'builtin'; del SPACE['@GV']",
		"SPACE['len'] = lambda v: 'own len'", "SPACE['abs'] = lambda v: 'own abs'", "SPACE.pop('len', None)", "SPACE.pop('abs', None)", "SPACE['str'] = repr", "SPACE.pop('str', None)", "SPACE['max'] = min", "SPACE.pop('max', None)",
		"SPACE['@f'] = @g", "SPACE['@f'] = lambda *a, **k: ('any', a)", "SPACE['@f'] = len", "SPACE['@f'] = @A", "@f.__code__ = @g.__code__", "@f.__code__ = (lambda a, b, c=1: 0).__code__", "@f.__code__ = (lambda: 'none').__code__", "@f.__defaults__ = (9,)", "@f.__defaults__ = None", "@f.__defaults__ = (8, 9)", "@f.__kwdefaults__ = {'z': 1}", "@h.__code__ = @g.__code__; @h.__defaults__ = (1, 2)", "del SPACE['@h']",
		"@A.m.__code__ = @B.m.__code__", "@A.m.__defaults__ = ('late default',)", "@A.fine.__kwdefaults__ = {'z': 'late z'}", "@A.fine.__defaults__ = ()",
		"@mod.x = 'other x'", "del @mod.x", "@mod.f = lambda a=0: ('other mod.f', a)", "del @mod.f", "@mod.__getattr__ = lambda name: ('module getattr', name)", "@mod.__dict__.update({'y' + str(z): z for z in range(40)})", "@mod.__class__ = type('M', (types.ModuleType,), {'zz': 'of the class', 'late': property(lambda s: 'late property')})", "SPACE['@mod'] = o",
		"@seq.append(i)", "@seq.clear()", "@seq.pop()", "@seq[:] = [7, 8]", "SPACE['@seq'] = (1, 2, 3)", "SPACE['@seq'] = 'text'", "SPACE['@seq'] = {1: 2, 3: 4}", "SPACE['@seq'] = range(2)", "SPACE['@seq'] = [1.5, 'z', None]",
		"gc.collect()", "switch()", "switch(); switch(); switch()", "switch(); @A.c = 'with a tool'", "switch(); o.__class__ = @B", "sys.setprofile(lambda *a: None); sys.setprofile(None)", "o.new1 = i; gc.collect(); del o.new1",
	}
)

var siteWord = regexp.MustCompile(`@?[A-Za-z_]+`)

// siteCommon are the words that nearly every change and instruction has.
var siteCommon = map[string]bool{"o": true, "i": true, "x": true, "@A": true, "self": true, "lambda": true, "SPACE": true, "del": true, "for": true, "in": true, "z": true,
	"if": true, "else": true, "None": true, "vars": true, "pop": true, "t": true, "v": true, "next": true, "range": true}

const siteOther = `class @Other:
    c = "of Other"
    def n(self, x=0):
        return ("n of Other", x)
`

const siteBase = `class @Base:
    def n(self, x=0):
        return ("n", x)
`

var siteName = regexp.MustCompile(`@[A-Za-z]+`)

// names returns s with the names of the block in place of @name, which is no
// decorator.
func (g *sitesGen) names(s string) string {
	return siteName.ReplaceAllStringFunc(s, func(name string) string {
		switch name {
		case "@property", "@staticmethod", "@classmethod":
			return name
		}
		return fmt.Sprintf("%s_%d", name[1:], g.k)
	})
}

func (g *sitesGen) line(ind int, format string, args ...any) {
	g.b.WriteString(strings.Repeat("    ", ind))
	g.b.WriteString(g.names(fmt.Sprintf(format, args...)))
	g.b.WriteByte('\n')
}

// block writes classes and functions of its own and a loop or two over
// instructions that use them.
func (g *sitesGen) block() {
	r := g.r
	class := siteClasses[r.intn(len(siteClasses))]
	base := siteBase
	if strings.Contains(class, `"__dict__"`) || strings.Contains(class, "__slots__") && r.chance(70) {
		base = strings.Replace(base, ":\n", ":\n    __slots__ = ()\n", 1)
	}
	// The change is made of one or two, at most every few steps.
	n := 12 + r.intn(50)
	g.b.WriteString("\n\n")
	g.b.WriteString(g.names(base + siteOther))
	g.b.WriteString("\n")
	g.line(0, "def @change(o, i, log, objs, x):")
	changes, key := "", ""
	if r.chance(30) {
		k := siteKeys[r.intn(len(siteKeys))]
		changes, key = k.change, k.value
		g.line(1, "%s", k.change)
	}
	for range 1 + r.intn(2) {
		if key != "" && r.chance(70) {
			break
		}
		change := siteChanges[r.intn(len(siteChanges))]
		changes += change + "\n"
		g.line(1, "%s", change)
	}
	at, every := 1+r.intn(n), 0
	if r.chance(25) || key != "" {
		every = 3 + r.intn(9)
	}
	inside := r.chance(50)
	g.line(0, "@hook = Hook(@change, %d, %d)", at, every)
	g.b.WriteString(g.names(class + siteBody + siteRest))
	// Most of the instructions have to do with what changes.
	var words []string
	for _, w := range siteWord.FindAllString(changes, -1) {
		if !siteCommon[w] {
			words = append(words, w)
		}
	}
	about := func(of []string) string {
		if key != "" && r.chance(60) {
			if s, ok := strings.CutPrefix(key, "!"); ok {
				return s
			}
			return "log.append(" + key + ")"
		}
		s := of[r.intn(len(of))]
		if len(words) == 0 || r.chance(30) {
			return s
		}
		for range 40 {
			for _, w := range siteWord.FindAllString(s, -1) {
				if slices.Contains(words, w) {
					return s
				}
			}
			s = of[r.intn(len(of))]
		}
		return s
	}
	// A class whose instances get a dict only when they need one.
	g.line(0, "class @L(%s):", []string{"dict", "int", "list", "str", "tuple", "set", "Exception", "float"}[r.intn(8)])
	g.line(1, "k = 20")
	g.line(1, "def m(self, x=0):")
	g.line(2, "@hook()")
	g.line(2, "return ('m of L', x)")
	g.line(1, "def ex(self, x):")
	g.line(2, "return ('ex of L', x)")
	g.line(0, "@l = @L()")
	g.line(0, "@it = %s", []string{"range(3)", "[4, 5, 6]", "(4, 5, 6)"}[r.intn(3)])
	where := r.intn(4) // the code of the loop: module, function, method, generator
	ind := 0
	switch where {
	case 1:
		g.line(0, "def @run():")
		ind = 1
	case 2:
		g.line(0, "class @Run:")
		g.line(1, "def run(self):")
		ind = 2
	case 3:
		g.line(0, "def @run():")
		ind = 1
	}
	g.line(ind, "log = []")
	if r.chance(50) {
		// A call with ** moves the registers of the loops: the item of a loop
		// that unpacks it is then not in one that the unpacking writes.
		g.line(ind, "pad = dict(**dict(a=None, b=None))")
	}
	g.line(ind, "objs = [@A()%s]", []string{"", "", ", @A(3)", ", @A(3), @B()", ", @C()", ", @D(), @A(2)", ", @B(), @C(), @D()", ", @B(), @C(), @D(), @A(5)"}[r.intn(8)])
	g.line(ind, "o = x = objs[-1]")
	g.line(ind, "live = @live(o)")
	g.line(ind, "inner = @closure(o)")
	g.line(ind, "for i in range(%d):", n)
	g.line(ind+1, "o = objs[%s]", []string{"0", "i % size(objs)", "i % size(objs)", "-1"}[r.intn(4)])
	if inside {
		g.line(ind+1, "@hook.args = o, i, log, objs, x")
	}
	places := 1 + r.intn(4)
	turn := r.intn(places) // the change comes before which of them
	for p := range places {
		if !inside && p == turn {
			if every != 0 {
				g.line(ind+1, "if i %% %d == %d:", every, r.intn(every))
			} else {
				g.line(ind+1, "if i == %d:", at-1)
			}
			g.line(ind+2, "try:")
			g.line(ind+3, "@change(o, i, log, objs, x)")
			g.line(ind+2, "except Exception as e:")
			g.line(ind+3, "note(log, e)")
		}
		g.line(ind+1, "try:")
		if r.chance(30) {
			g.line(ind+2, "%s", about(siteStatements)) // one line: the body of a for goes to its end
		} else {
			s := about(siteValues)
			if !strings.Contains(s, "log.append(") {
				s = "log.append(" + s + ")"
			}
			g.line(ind+2, "%s", s)
		}
		g.line(ind+1, "except Exception as e:")
		g.line(ind+2, "note(log, e)")
		if where == 3 && r.chance(60) {
			g.line(ind+1, "yield i")
		}
	}
	if where == 3 {
		g.line(ind+1, "yield -i")
	}
	g.line(ind, "@hook.args = None")
	g.line(ind, "switch(False)")
	g.line(ind, "restore()")
	g.line(ind, "try:")
	g.line(ind+1, "emit(%d, log)", g.k)
	g.line(ind, "except Exception as e:") // of a method that a change put in
	g.line(ind+1, "emit(%d, type(e).__name__, str(e))", g.k)
	if where != 0 && (key != "" || r.chance(50)) {
		g.line(0, "SPACE['@GV'] = SPACE.pop('@GV')") // the last entry of the table
	}
	switch where {
	case 1:
		g.line(0, "@run()")
	case 2:
		g.line(0, "@Run().run()")
	case 3:
		g.line(0, "emit(sum(1 for _ in @run()))")
	}
}
