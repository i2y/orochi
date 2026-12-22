package gentest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
	"github.com/i2y/orochi/internal/bytecode"
)

// diffPrelude is the start of the programs of TestDifferential: the
// pools of arguments, the formats of results (a float by its bits, a list
// or a tuple by its items) and of exceptions (type, message and formatted
// traceback, each traceback printed once), and the calls: at a call site
// f(...) of the function's own, not f(*args) (CALL_FUNCTION_EX), which does
// not enter compiled code, and by map. Each call gets copies of the list
// arguments, which are printed after it, so that the stores of the two
// runs are compared too.
const diffPrelude = `
import random, struct, traceback

M = 2**63 - 1
m = -2**63

def F(bits):
    return struct.unpack('<d', struct.pack('<Q', bits))[0]

def fmt(r):
    if type(r) is float:
        return 'float ' + struct.pack('<d', r).hex()
    if isinstance(r, (list, tuple)):
        return type(r).__name__ + '[' + ', '.join(fmt(x) for x in r) + ']'
    return type(r).__name__ + ' ' + repr(r)

tbs = {}
def result(call):
    try:
        return fmt(call())
    except Exception as e:
        text = ''.join(traceback.format_exception(e))
        n = tbs.get(text)
        if n is None:
            n = tbs[text] = len(tbs)
            print('traceback', n)
            print(text, end='')
        return 'raises %s %s (traceback %d)' % (type(e).__name__, e, n)

# caller returns a function whose call f(...) of the function is a call
# site of its own, which only that function reaches: a polymorphic site
# stops entering compiled code once its cache gives up.
def caller(f, n):
    params = ', '.join('a%d' % i for i in range(n))
    ns = {'f': f}
    exec('def call(%s):\n    return f(%s)\n' % (params, params), ns)
    return ns['call']

rng = random.Random(20261219)
INTS = [0, 1, -1, 2, -2, 3, 7, -7, 63, 64, M, m, M - 1, m + 1, 2**53 + 1, -2**53 - 1,
        10, -10, 31, 32, 53, 1000, 2**31, -2**31, 2**32, -2**32, 2**53, -2**53, 2**62, -2**62,
        3037000499, 3037000500, -3037000500, 4611686018427387904, 2**53 - 1, 123456789]
INTS += [rng.randrange(m, M + 1) for _ in range(12)]
INTS += [rng.randrange(-1000, 1001) for _ in range(12)]
INTS += [rng.randrange(-2**33, 2**33) for _ in range(6)]
INTS += [2**53 + rng.randrange(-4, 5) for _ in range(3)]
INTS += [2**64, -2**70]
FLOATS = [0.0, -0.0, 1.0, -1.0, 0.5, 3.0, math_inf := float('inf'), -math_inf, F(0x7ff8000000000000),
          F(0xfff8000000000000), 5e-324, -1e-310, 1e308, -1.7976931348623157e308, 2.0**63, 0.1,
          F(0x7ff8000000000001), F(0xfff4000000000000), F(0x7ff0000000000001), F(0x7ff80000deadbeef),
          -0.5, 2.0, -3.0, 4.0, 2.5, -2.5, 1.5, 1e16, 2.0**53, -2.0**63, 9.223372036854775e18,
          2.2250738585072014e-308, 1e-200, 1e200, 1e-5, 7.0, 0.75, 100.0, 1e10, -1e-320]
FLOATS += [rng.uniform(-1e6, 1e6) for _ in range(8)]
FLOATS += [F(rng.getrandbits(64)) for _ in range(8)]
FLOATS += [rng.uniform(-10.0, 10.0) for _ in range(8)]
FLOATS += [10.0 ** rng.uniform(-320.0, 308.0) * rng.choice((1, -1)) for _ in range(4)]
BOOLS = [False, True]
SMALL = [-3, -1, 0, 1, 2, 3, 5, 10, 17, 25]
SHIFTS = [-1, 0, 1, 2, 3, 31, 32, 52, 53, 62, 63, 64, 65, 100, 1000, -64]

# The lists and tuples: empty, of one item, of special and random values,
# and of items of another type (a big int, a bool or a float in a list of
# ints, an int in a list of floats), which compiled code reads by stopping;
# an instance of a subclass, which the entry guards refuse.
class LS(list):
    pass
class TS(tuple):
    pass
NAN, INF = F(0x7ff8000000000000), float('inf')
LISTS_I = [[], [0], [1, 2, 3], [M, -1, m], [2**70, 1], [1, True], LS([1, 2]),
           [5, 4, 3, 2, 1, 0, -1, -2], [7], [3, 1.5], [M - 1, 1], [-5, 10, 100], [2, 3], [0, 0, 0],
           [1, 2**63], [rng.randrange(m, M + 1) for _ in range(5)], [rng.randrange(-100, 101) for _ in range(9)]]
LISTS_F = [[], [0.5], [1.0, -0.0, 2.5], [NAN, INF, -INF], [1.0, 2], LS([1.0, 2.0]), [-0.0],
           [F(0xfff8000000000000), 5e-324, -1e-310], [1e308, 1e308], [3.0, 4.0], [0.1, 0.2, 0.3, 0.4],
           [True, 1.0], [-1.5, 2.5, -3.5, 4.5, 6.0], [2.0**63, -2.0**63], [F(0x7ff80000deadbeef), 1.0],
           [rng.uniform(-1e6, 1e6) for _ in range(6)]]
LISTS_B = [[], [True], [False, True], [True, True, False], [1, True], LS([True, False]), [False],
           [True, False, True, False], [None, True], [False, False]]
TUPLES_I = [(), (0,), (1, 2, 3), (M, -1, m), (2**70, 1), (True, 2), TS((1, 2)), (5, 4, 3), (1, 2),
            (-7, 7), (1.5, 2), (M - 1, 1, 2), tuple(rng.randrange(-100, 101) for _ in range(7))]
TUPLES_F = [(), (0.5,), (1.0, -0.0, 2.5), (NAN, INF, -INF), (1.0, 2), TS((1.0, 2.0)), (3.0, 4.0),
            (1e308, 2.0, 0.5), (-0.0, 0.0), (5e-324, 1.0, -1.0), tuple(rng.uniform(-10.0, 10.0) for _ in range(3))]
class SS(str):
    pass
STRS = ['a', 'z', ' ', '\0', '\x7f', '\x80', '\xe9', '\u3042', '\ud800', '\U0001f600', '\U0010ffff', '', 'ab', SS('q')]
# The strs of the operations on text: each width of characters, whitespace and
# separators, prefixes of each other, long ones, and an instance of a subclass.
TEXTS = ['ab', '', 'a', '\xe9', 'a\u3042b\U0001f600', 'hello world', SS('sub'), 'b', '\u3042', 'aXbXc', 'abc',
         '\U0001f600', '\ud800', 'ABab', '\xe9a\xff', ' \t a\n', '\x00', 'a', 'Hello, World! 123', 'a,b,,c',
         '\u65e5\u672c\u8a9e\u65e5\u672c', 'ab' * 20, 'ab' * 20 + '\u3042', 'x' * 300, '\u01c5\u03a3', 'aeiou', '-12', '3.5e2']
# The strs of functions named spec_*, format specifications, format_*, formats
# of %, and num_*, numbers and what looks like them.
SPECS = ['', 'd', '5', '.2f', '05', '<5', '>8', '^7', '*^9', '+', ',', '_', 'x', '#x', 'X', 'o', 'b', 'c', 'n', 'e', '.3e', 'g', '%',
         '.1%', '10.3f', 's', 'q', '.', '5.d', '9' * 20, '\u3042>7', '+,.2f', '=+8', 'z.1f', '#.0f', ' ', '{}']
FORMATS = ['%d', '%s', 'x', '%5d|', '%-6s|', '%05.1f', '%x', '%#o', '%c', '%r', '%a', '%%', '%', '', '%s%s', '%(a)s', '%q', '\u3042%s', '%*d', '%+i', '%.3g']
NUMBERS = ['0', '7', '-12', '+5', ' 42 ', '1_000', '_1', '', '-', 'ff', '0x1f', '101', 'zz', '3.5', '-1e3', '.5', '1e400', 'nan', '-inf', 'infinity', 'x',
           '999999999999999999', '1000000000000000000', '9223372036854775807', '9223372036854775808', '-9223372036854775808', '1' * 30,
           '\u0663\u0664', '7\xe9', '\t8\n', '1 2', '--1', '0b11', '1__0', '\ud800', SS('9'), '0.1', '2.2250738585072014e-308', '1e22']
TUPLES_B = [(), (True,), (False, True), (True, 1), TS((True,)), (False, False), (True, False, True), (None,)]
POOLS = {'i': INTS, 'f': FLOATS, 'b': BOOLS, 's': SMALL, 'h': SHIFTS,
         'c': STRS, 'S': TEXTS, 'X': SPECS, 'R': FORMATS, 'N': NUMBERS, 'L': LISTS_I, 'F': LISTS_F, 'B': LISTS_B, 'T': TUPLES_I, 'U': TUPLES_F, 'W': TUPLES_B}

def fresh(args):
    return tuple(type(a)(a) if isinstance(a, list) else a for a in args)

def arglists(kinds):
    pools = [POOLS[k] for k in kinds]
    if len(kinds) == 0:
        return [()]
    if len(kinds) == 1:
        return [(a,) for a in pools[0]]
    if len(kinds) == 2:
        lists = [(a, b) for a in pools[0][:16] for b in pools[1][:16]]
        lists += [(rng.choice(pools[0]), rng.choice(pools[1])) for _ in range(100)]
        return lists
    lists = [(a, b, c) for a in pools[0][:7] for b in pools[1][:7] for c in pools[2][:7]]
    lists += [(rng.choice(pools[0]), rng.choice(pools[1]), rng.choice(pools[2])) for _ in range(60)]
    return lists

# Each call is made at a call site (CALL_PY_AOT) and by map
# (_PyFunction_Vectorcall), on copies of the lists, which are printed after
# the call.
def run(name, kinds):
    f = getattr(mod, name)
    call = caller(f, len(kinds))
    for args in arglists(kinds):
        a1, a2 = fresh(args), fresh(args)
        r1 = result(lambda: call(*a1))
        r2 = result(lambda: next(map(f, *[[a] for a in a2])))
        after = [fmt(a) for a in a1 + a2 if isinstance(a, list)]
        print(name, ' '.join(fmt(a) for a in args), r1, r2, *after)
`

// diffKinds returns the pools of the arguments of fn: i, f and b for int,
// float and bool parameters; s, small ints, for the int parameters of a
// function with a loop or a call, which may run as often as an argument
// says, with a list, a tuple or a str parameter, which they index, or named
// width_*, whose results are as long as they say; h, shift
// counts and exponents, for the right operand of << and **, where the
// interpreter would compute ints of 2**63 bits; c, strs, of one character
// and of other lengths, for the functions of ord; X, format specifications; R,
// formats of %; N, numbers; S, other strs; L, F and B for lists of ints, floats
// and bools, T, U and W for tuples of them.
func diffKinds(fn *aot.Function) string {
	small := strings.HasPrefix(fn.Name, "width_")
	for _, p := range fn.Params {
		if p.Kind == aot.KindList || p.Kind == aot.KindTuple || p.Kind == aot.KindStr {
			small = true
		}
	}
	for pc, in := range fn.Instrs {
		op := fn.Code.Instrs[pc].Op
		if in.Reachable && (op == bytecode.OpJumpBackward || op == bytecode.OpCall && in.Call.Kind == aot.CallFunc) {
			small = true
		}
	}
	shifts := strings.HasPrefix(fn.Name, "pow_") || strings.HasPrefix(fn.Name, "ipow_") ||
		strings.HasPrefix(fn.Name, "lshift_") || strings.HasPrefix(fn.Name, "ilshift_")
	var b strings.Builder
	for i, p := range fn.Params {
		switch {
		case p.Kind == aot.KindList || p.Kind == aot.KindTuple:
			letters := "LFB"
			if p.Kind == aot.KindTuple {
				letters = "TUW"
			}
			b.WriteByte(letters[map[aot.Kind]int{aot.KindInt: 0, aot.KindFloat: 1, aot.KindBool: 2}[p.Elem.Kind]])
		case p.Kind == aot.KindStr && strings.HasPrefix(fn.Name, "ord_"):
			b.WriteByte('c')
		case p.Kind == aot.KindStr && strings.HasPrefix(fn.Name, "spec_"):
			b.WriteByte('X')
		case p.Kind == aot.KindStr && strings.HasPrefix(fn.Name, "format_") && i == 0:
			b.WriteByte('R')
		case p.Kind == aot.KindStr && strings.HasPrefix(fn.Name, "num_"):
			b.WriteByte('N')
		case p.Kind == aot.KindStr:
			b.WriteByte('S')
		case p.Kind == aot.KindFloat:
			b.WriteByte('f')
		case p.Kind == aot.KindBool:
			b.WriteByte('b')
		case shifts && i == 1:
			b.WriteByte('h')
		case small:
			b.WriteByte('s')
		default:
			b.WriteByte('i')
		}
	}
	return b.String()
}

// TestDifferential runs every function of the hand-written corpus on
// arguments of its parameters' types, interpreted and compiled, and
// compares the results,
// by repr and a float by its bits, and the exceptions, by type, message
// and formatted traceback: special values (0, -0.0, int64's bounds, NaNs
// of both signs with payloads, signaling NaNs, infinities, subnormals,
// huge values, ints past int64, which the entry guards leave to the
// interpreter) and random ones. The compiled code of every function must
// have run.
func TestDifferential(t *testing.T) {
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name == gentest.RandomModule || m.Name == gentest.DefsModule || m.Name == gentest.ArgsModule || m.Name == gentest.ObjectsModule {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			var prog strings.Builder
			fmt.Fprintf(&prog, "import %s as mod\n%s\n", m.Name, diffPrelude)
			accepted := reports[i].Accepted()
			for _, fn := range accepted {
				fmt.Fprintf(&prog, "run(%q, %q)\n", fn.Name, diffKinds(fn))
			}
			out, c := kernelCompare(t, prog.String())
			for _, fn := range accepted {
				if c.entries[funcIndex(m.Name+"."+fn.QualName)] == 0 {
					t.Errorf("the compiled code of %s.%s did not run", m.Name, fn.QualName)
				}
			}
			t.Logf("%d lines, %d functions; %v", strings.Count(out, "\n"), len(accepted), c.total())
		})
	}
}

// total sums the counts of the functions.
func (c counts) total() string {
	var e, s, u int64
	for i := range c.entries {
		e += c.entries[i]
		s += c.stops[i]
		u += c.unwinds[i]
	}
	return fmt.Sprintf("%d entries, %d stops, %d unwinds", e, s, u)
}

// Keep the import of compiled, whose init registers the functions, also
// when no other test refers to it.
var _ = compiled.Names
