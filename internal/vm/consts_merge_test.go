package vm

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestConstsMergeLikeCPython compares co_consts of code that has equal
// constants, as the constant cache of CPython 3.15 merges them.
func TestConstsMergeLikeCPython(t *testing.T) {
	prelude := `import types
def show(code):
    out = []
    for c in code.co_consts:
        if isinstance(c, types.CodeType):
            out.append('<code %s %d %s>' % (c.co_name, c.co_firstlineno, show(c)))
    return '[' + ', '.join(out) + ']'
def results(ns):
    out = []
    for k, v in sorted(ns.items()):
        if isinstance(v, types.FunctionType) and v.__code__.co_argcount == 0:
            try:
                r = v()
            except BaseException as e:
                r = type(e).__name__
            out.append('%s=%s' % (k, deep(r)))
    return ' '.join(out)
def deep(r):
    if isinstance(r, float):
        return 'float:%r:%d' % (r, __import__('math').copysign(1, r))
    if isinstance(r, (tuple, list)):
        return type(r).__name__ + '(' + ','.join(deep(x) for x in r) + ')'
    if callable(r) or hasattr(r, 'close'):
        if hasattr(r, 'close'):
            r.close()
        return type(r).__name__
    return '%s:%r' % (type(r).__name__, r)
def run(src, name):
    co = compile(src, 'x', 'exec')
    ns = {}
    try:
        exec(co, ns)
    except BaseException as e:
        ns = {'exc': type(e).__name__}
    ns.pop('__builtins__', None)
    print(name, show(co), results(ns))
`
	var large, largeGen strings.Builder
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&large, "def f%d(): return %d\n", i, i)
	}
	large.WriteString("a = lambda: 1; b = lambda: 1\ntry:\n    pass\nfinally:\n    c = lambda: 2\n    d = [i for i in a]\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&largeGen, "def f%d(x): return all(i for i in x), tuple(i for i in x)\n", i)
	}
	largeGen.WriteString("def g(x):\n    return all(i for i in x), all(i for i in x)\n")
	cases := map[string]string{
		"large table":        large.String(),
		"large genexps":      largeGen.String(),
		"l int bool float":   "f = lambda: 0; g = lambda: False; h = lambda: 0.0; i = lambda: -0.0; j = lambda: 0j; k = lambda: 0",
		"l one one":          "f = lambda: 1; g = lambda: True; h = lambda: 1.0; i = lambda: 1",
		"l nan":              "n = float('nan')\nf = lambda: 1e999 - 1e999; g = lambda: 1e999 - 1e999; h = lambda: 1e999 * 0",
		"l tuples":           "f = lambda: (1, 2); g = lambda: (1, 2.0); h = lambda: (1, 2); i = lambda: (1, True); j = lambda: (1, 2)",
		"l tuple zero":       "f = lambda: (0.0,); g = lambda: (-0.0,); h = lambda: (0,); i = lambda: (False,); j = lambda: (0.0,)",
		"l nested tuple":     "f = lambda: ((1,), (1,)); g = lambda: ((1,), (1.0,)); h = lambda: ((1,), (1,))",
		"l frozenset":        "f = lambda x: x in {1, 2}; g = lambda x: x in {2, 1}; h = lambda x: x in {1, 2}",
		"l frozenset zero":   "f = lambda: 0 in {0.0, 1}; g = lambda: 0 in {-0.0, 1}; h = lambda: 0 in {False, 1}; i = lambda: 0 in {0.0, 1}",
		"l fs nested":        "f = lambda: 1 in {(1, 2), 3}; g = lambda: 1 in {(1.0, 2), 3}; h = lambda: 1 in {(1, 2), 3}",
		"l bytes str":        "f = lambda: b'a'; g = lambda: 'a'; h = lambda: b'a'; i = lambda: 'a'; j = lambda: ''; k = lambda: b''",
		"l str types":        "f = lambda: ('a', b'a'); g = lambda: (b'a', 'a'); h = lambda: ('a', b'a')",
		"l none ellipsis":    "f = lambda: None; g = lambda: ...; h = lambda: None",
		"l big":              "f = lambda: 10**30; g = lambda: 10**30 + 1; h = lambda: 1000000000000000000000000000000",
		"lambdas same line":  "f = lambda: 1; g = lambda: 1",
		"lambdas two lines":  "f = lambda: 1\ng = lambda: 1",
		"lambdas differ":     "f = lambda: 1; g = lambda: 2",
		"lambdas three":      "f = lambda: 1; g = lambda: 1; h = lambda: 1",
		"nested equal defs":  "def a():\n    def f():\n        return 1\n    def g():\n        return 1\n    return f, g",
		"nested same line":   "def a():\n    f = lambda: 1; g = lambda: 1\n    return f, g",
		"nested lambdas":     "f = lambda: (lambda: 1); g = lambda: (lambda: 1)",
		"nested lambdas2":    "f = lambda: (lambda: 1)\ng = lambda: (lambda: 1)",
		"zeros":              "x = (0.0, -0.0, 0, False, 0.0, -0.0, 0j, -0j)",
		"zeros in code":      "f = lambda: (0.0, -0.0)\ng = lambda: (-0.0, 0.0)\nh = lambda: (0.0, -0.0)",
		"zeros lambdas line": "f = lambda: -0.0; g = lambda: 0.0",
		"int bool float":     "def f(): return 0, False, 0.0, 1, True, 1.0, 0, False",
		"nan":                "def f(): return float('nan'), 1e999 - 1e999\nx = (1e999*0, 1e999*0)",
		"nan lambdas":        "f = lambda: 1e999 - 1e999; g = lambda: 1e999 - 1e999",
		"tuples":             "x = ((1, 2), (1, 2), (1, 2.0), (1, True), ((1,), (1,)), ((1,), (1,)))",
		"tuples zero":        "x = ((0.0,), (-0.0,), (0,), (False,), (0.0,), (-0.0,))",
		"frozensets":         "x = (1 in {1, 2}, 1 in {2, 1}, 1 in {1, 2}, 0 in {0.0, 1}, 0 in {-0.0, 1}, 0 in {False, 1})",
		"frozenset nested":   "x = (1 in {(1, 2), 3}, 1 in {(1, 2), 3}, 1 in {(1.0, 2), 3})",
		"bytes str":          "x = (b'a', 'a', b'a', 'a', b'', '', b'', '')",
		"str unicode":        "x = ('a', 'a', 'é', 'é', 'a\\x00', 'a')",
		"bool code":          "def f(): return True, 1, False, 0, True",
		"ellipsis none":      "def f(): return None, ..., None, ...",
		"complex":            "def f(): return 1j, 1j, 1+0j, 0j, -0j, 0j",
		"big int":            "def f(): return 10**30, 1000000000000000000000000000000, 10**30",
		"genexp inline":      "def f(x):\n    return all(i for i in x), all(i for i in x)",
		"genexp inline2":     "def f(x):\n    return all(i for i in x), any(i for i in x), tuple(i for i in x)",
		"genexp inline line": "def f(x): return all(i for i in x), all(i for i in x)",
		"finally":            "def f():\n    try:\n        return 1\n    finally:\n        g = lambda: 1\n        g()\n",
		"finally nan":        "def f(x):\n    try:\n        if x: return 1\n    finally:\n        g = lambda: 1e999 - 1e999\n",
		"finally zeros":      "def f(x):\n    try:\n        if x: return 1\n    finally:\n        g = lambda: (0.0, -0.0)\n",
		"finally two exits":  "def f():\n    for i in x:\n        try:\n            if i: break\n            continue\n        finally:\n            q = [j for j in range(i)]\n    return q",
		"class equal":        "class A:\n    def f(self): return 1\n    def g(self): return 1\n",
		"default lambdas":    "def f(a=lambda: 1, b=lambda: 1): pass",
		"comp same line":     "x = [lambda: i for i in []] + [lambda: i for i in []]",
		"comp equal":         "x = [i for i in y]; z = [i for i in y]",
		"comp same line2":    "x = [i for i in y]; z = [i for i in y]",
		"lambda args":        "f = lambda a: a; g = lambda a: a; h = lambda b: b",
		"lambda defaults":    "f = lambda a=1: a; g = lambda a=1: a; h = lambda a=2: a",
		"async lambdas":      "async def f(): pass\nasync def g(): pass",
		"quals":              "class A:\n    f = lambda: 1; g = lambda: 1\nclass B:\n    f = lambda: 1; g = lambda: 1",
	}
	// Run all in one program so that a difference shows by name.
	src := prelude
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		src += "run(" + strconv.Quote(cases[n]) + ", " + strconv.Quote(n) + ")\n"
	}
	checkSameAsCPython(t, src)
}
