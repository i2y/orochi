package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/compiler"
)

// checkFreeingRegisters is checkSameAsCPython for src, where the functions free
// their registers early too, as only a function with very many does otherwise
// (compiler.ReleaseRegistersFrom): then a register has many values one after the
// other.
func checkFreeingRegisters(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	defer func(from int) { compiler.ReleaseRegistersFrom = from }(compiler.ReleaseRegistersFrom)
	for _, from := range []int{compiler.ReleaseRegistersFrom, 32, 16, 8} {
		compiler.ReleaseRegistersFrom = from
		if out, err, status := runOrochi(src); out != wantOut || err != wantErr || status != wantStatus {
			t.Errorf("registers free from %d on: status %d, want %d\nstdout:\n%s\nstderr:\n%s", from, status, wantStatus, lineDiff(out, wantOut), lineDiff(err, wantErr))
		}
	}
}

// TestHandledExceptionOneRegister: the previous exception may go where the new one
// is, when a finally clause has no more use for that register. The instruction once
// wrote it there first, and the clause then handled the previous exception in place
// of its own.
func TestHandledExceptionOneRegister(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `import sys
def f():
    try: raise KeyError(1)
    finally: return sys.exception()
def g():
    try: raise ValueError(2)
    except ValueError: return f(), sys.exception()
`, "<one>")
	changed := 0
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		if co.coQualname.goString() != "f" {
			return
		}
		// The exception arrives in the register for the previous one.
		for pc := range co.code {
			in := &co.code[pc]
			if in.Op != bytecode.OpPushExcInfo {
				continue
			}
			for i := range co.coExceptiontable {
				if h := &co.coExceptiontable[i]; int(h.Target) == pc && h.Reg == in.B && !h.Lasti {
					h.Reg, changed = in.A, changed+1
				}
			}
			in.B = in.A
			break
		}
	})
	if changed == 0 {
		t.Fatal("f has no handler to change")
	}
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	for _, code := range []Value{module.value(), marshalTestCompile(t, ts, "got = repr((f(), g(), sys.exception()))", "<run>").value()} {
		if PyEval_EvalCode(ts, code, asDict(globals), globals).IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	const want = "(KeyError(1), (KeyError(1), ValueError(2)), None)"
	if got := asStr(PyDict_GetItemString(ts, globals, "got")).goString(); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// TestRandomPrograms compares random functions with CPython: nested try
// statements, with, loops, match, comprehensions, displays and calls, in plain
// functions, generators and coroutines, with garbage collections in between. It
// prints a digest for each of what the function returned, raised and saw in
// sys.exception() at each step. print(program(n)) shows the source of number n.
func TestRandomPrograms(t *testing.T) {
	checkFreeingRegisters(t, `import gc, hashlib, random, sys, warnings
warnings.simplefilter("ignore")
log = []
def chain(e, depth=0):
    if e is None or depth > 5: return None
    tb, lines = e.__traceback__, []
    while tb is not None: lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno)); tb = tb.tb_next
    return (type(e).__name__, str(e), lines, e.__suppress_context__, chain(e.__cause__, depth + 1), chain(e.__context__, depth + 1),
            [chain(x, depth + 2) for x in getattr(e, "exceptions", ())])
def look(n):
    if n % 41 == 0: gc.collect()
    log.append((n, chain(sys.exception())))
    return n
def note(*a, **k): log.append((a, k)); return len(a)
class Own(Exception): pass
class P:
    __match_args__ = ("q", "r")
    def __init__(self, q, r): self.q = q; self.r = r
class C:
    def __init__(self, n): self.n = n
    def __enter__(self): return self.n
    def __exit__(self, t, e, tb): log.append(("exit", self.n, chain(e))); return self.n % 3 == 0
    async def __aenter__(self): await Tick(self.n); return self.n
    async def __aexit__(self, t, e, tb): await Tick(self.n); return self.__exit__(t, e, tb)
class Tick:
    def __init__(self, n): self.n = n
    def __await__(self): return (yield self.n) or 1
async def count(n):
    for i in range(n):
        if i: await Tick(i)
        yield i
NAMES = ["KeyError", "IndexError", "ValueError", "AttributeError", "Own", "Exception", "Exception", "(KeyError, Own)"]
class Generator:
    def __init__(self, r): self.r = r; self.n = 0; self.kind = r.choice(["def", "def", "generator", "async"])
    def num(self): self.n += 1; return self.n
    def value(self, depth=2):
        r = self.r; n = self.num(); v = self.value
        if depth == 0: return r.choice([f"look({n})", "x", str(n), "d['n']", "len(d)"])
        d = depth - 1
        return r.choice([
            lambda: v(0), lambda: v(0), lambda: f"({v(d)} + {v(d)})", lambda: f"note({v(d)}, k={v(d)}, **{{'a{n}': {v(d)}, 'b': {v(d)}}})", lambda: f"note(*[{v(d)}, {v(d)}], {v(d)})",
            lambda: f"len({{'a': {v(d)}, **d, 'b': {v(d)}}})", lambda: f"sum([{v(d)} for i in range(2) if i or {v(d)}])", lambda: f"len({{i: {v(d)} for i in range(2)}})",
            lambda: f"sum({v(0)} for i in range(2))", lambda: f"len(f'{{{v(d)}}}-{{x!r:>5}}{{{v(d)}:{{len(d)}}}}')", lambda: f"({v(d)} if x % 2 else {v(d)})",
            lambda: f"(0 < {v(d)} < {v(d)})", lambda: f"(lambda a, b={v(d)}: a + b)({v(d)})", lambda: f"(x and {v(d)} or {v(d)})", lambda: f"(y := {v(d)})", lambda: f"len([*range(2), {v(d)}, *d])"])()
    def raising(self):
        n = self.num()
        return self.r.choice([f"{{}}[{n}]", f"[][{n}]", f"None.a{n}", f"int('x{n}')", f"raise ValueError({n})", f"raise Own({n})", f"raise KeyError({n}) from None", f"raise IndexError({n}) from Own({n})", f"undefined{n}",
            f"note(x, {{}}[{n}], look({n}))", f"y = {{'a': x, **d, 'b': [][{n}]}}", f"raise ExceptionGroup('g{n}', [KeyError({n}), Own({n})])"])
    def block(self, ind, depth, loop=False, handler=False, leave=True):
        r = self.r; out = []; p = "    " * ind; a = "async " if self.kind == "async" else ""
        def sub(**k): return self.block(ind + 1, depth - 1, **({"loop": loop, "handler": handler, "leave": leave} | k))
        for _ in range(r.choice((1, 1, 2, 2, 3))):
            k = r.random(); n = self.num()
            if depth > 0 and k < 0.36:
                star = r.random() < 0.12; clauses = r.choice((0, 1, 1, 1, 2)); inside = {"handler": True} | ({"loop": False, "leave": False} if star else {})
                out += [p + "try:"] + sub()
                for _ in range(clauses): out += [p + f"except{'*' * star} {r.choice(NAMES)}{r.choice(['', ' as e'])}:"] + sub(**inside)
                if clauses and r.random() < 0.2: out += [p + "else:"] + sub()
                if not clauses or r.random() < 0.2: out += [p + "finally:"] + sub()
            elif depth > 0 and k < 0.42: out += [p + f"for i{ind} in {r.choice(['range(2)', '[x, x + 1]', 'list(d)'])}:"] + sub(loop=True)
            elif depth > 0 and k < 0.44 and a: out += [p + f"async for i{ind} in count(2):"] + sub(loop=True)
            elif depth > 0 and k < 0.47: out += [p + f"while x < {n + 9}:", p + f"    x += {n // 2 + 5}"] + sub(loop=True)
            elif depth > 0 and k < 0.53: out += [p + r.choice([a, ""]) + r.choice([f"with C({n}) as w:", f"with C({n}), C({n + 1}):"])] + sub()
            elif depth > 0 and k < 0.60:
                out += [p + f"match {r.choice(['[x, 1, d]', 'P(x, d)', 'd', 'x'])}:"]
                for c in r.sample([f"[1 | 2 as q, *rest] if look({n}):", "P(q, {'n': v, **rest}):", f"{{'n': q}} if x % 2:", "P(q=0) | P(r=0) | [0, _, _]:", f"int() if look({n}) % 2:"], 2) + ["_:"]:
                    out += [p + "    case " + c] + self.block(ind + 2, depth - 1, loop, handler, leave)
            elif k < 0.70: out.append(p + f"look({n})")
            elif k < 0.80: out.append(p + r.choice(["x += ", "y = ", "d['m'] = ", ""]) + self.value())
            elif k < 0.90: out.append(p + (f"if x % {r.randint(2, 4)}: " if r.random() < 0.5 else "") + self.raising())
            elif k < 0.92 and handler: out.append(p + "raise")
            elif k < 0.94 and loop: out.append(p + r.choice(["break", "continue"])); break
            elif k < 0.955 and leave: out.append(p + (f"return {self.value(1)}" if self.kind != "generator" else "return " + str(n))); break
            elif self.kind == "generator": out.append(p + r.choice([f"yield {n}", f"x += (yield {self.value(1)}) or 1", f"yield from range({n}, {n + 2})"]))
            elif a: out.append(p + f"x += await Tick({n})")
            else: out.append(p + f"x += {n}")
        return out
def program(seed):
    g = Generator(random.Random(seed)); body = g.block(1, 4)
    return f"{'async ' if g.kind == 'async' else ''}def f(d, x=0):\n" + "\n".join(body) + "\n" + ("    if x < -1: yield\n" if g.kind == "generator" else "")
def drive(g):
    out = []
    try:
        for step in range(14): out.append(g.throw(Own(step)) if step % 6 == 5 else g.send(step if step else None))
    except StopIteration as e: return out, e.value
    g.close()
    return out
def run(src):
    log.clear(); ns = {"look": look, "note": note, "C": C, "P": P, "Own": Own, "Tick": Tick, "count": count}
    try: exec(compile(src, "<p>", "exec"), ns)
    except SyntaxError as e: return str(e)
    for n in range(3):
        try:
            r = ns["f"]({"n": n}, n)
            log.append(("returned", drive(r) if hasattr(r, "send") else r))
        except Exception as e: log.append(("raised", chain(e)))
        if sys.exception() is not None: log.append("an exception is left")
    return repr(log)

for k in range(4501, 4751):
    t = run(program(k))
    print(k, len(t), hashlib.md5(t.encode()).hexdigest())
`)
}
