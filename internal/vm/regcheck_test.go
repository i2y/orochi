//go:build framestress && regcheck

package vm

import (
	"strings"
	"sync"
	"testing"
)

// regcheckProgram has the common operations, in functions that run often enough to be
// specialized.
const regcheckProgram = `
import types
def f(a, b=2, *c, d=4, **e): return a + b + d + len(c) + len(e)
class A:
    def __init__(self, x): self.x = x
    @property
    def p(self): return self.x
    def m(self, y): return self.x + y
class B(A):
    def __init__(self, x): super().__init__(x)
    def m(self, y): return super().m(y) + 1
class Manager:
    def __enter__(self): return 3
    def __exit__(self, *args): return True
def gen(n):
    got = []
    for i in range(n): got.append((yield i * 2))
    return got
def outer(n):
    got = yield from gen(n)
    yield len(got)
@types.coroutine
def wait(x): return (yield x)
async def co(n):
    total = 0
    for i in range(n): total += await wait(i)
    return total
async def agen(n):
    for i in range(n):
        await wait(i)
        yield i
async def consume(n):
    return [x async for x in agen(n) if x % 2]
def drive(c):
    sent = 0
    try:
        while True: sent = c.send(sent and sent + 1 or None) or 1
    except StopIteration as e: return e.value
def text(i, w): return f"{i:3}{i!r}{w}{i:>{w}}"
def compare(a, b):
    n = 0
    if a < b: n += 1
    if a == b or a is None: n += 2
    n += (a > b) + (a != b)
    if a in (1, 2, b): n -= 3
    return n
def match(v):
    match v:
        case {"a": x, **rest}: return x, rest
        case [x, *rest]: return x, rest
        case B(x=x): return x, None
        case str() | None: return v, 1
def main():
    t = 0
    for i in range(60):
        t += f(i) + f(i, 3, 4, 5, d=1, z=3) + f(*[i, 1], **{"d": 2, "y": 1})
        b = B(i)
        t += b.m(2) + b.p
        b.x = i - 1
        b.x += 2
        try:
            if i % 7 == 0: raise ValueError(i)
            if i % 7 == 1: [][i]
        except ValueError as e: t += e.args[0]
        except (KeyError, IndexError): t += 1
        finally: t += b.x
        a, *r = [1, 2, 3]
        u, v = r
        t += u * v // 2 - (u << 2) % 5
        with Manager() as three:
            t += three
            if i % 5 == 0: 1 / 0
        d = {"a": i, **{"b": 2}}
        d["c"] = [i, *r]
        d["c"][0] += 1
        del d["b"]
        t += sum(d["c"]) + len(d["c"][1:])
        t += len(text(i, 5)) + compare(i, 9) + compare(i, None is d or i)
        t += len({x for x in range(i % 5)}) + len({x: 1 for x in range(3)}) + len([*r, *(1, 2)])
    print(t, [match(v) for v in ({"a": 1, "b": 2}, [1, 2, 3], B(4), "s", None)])
    print(list(gen(5)), [x * x for x in range(5) if x % 2], list(outer(3)), [y for x in range(3) for y in (x, x)])
    print(drive(co(5)), drive(consume(6)))
    x = 1
    def inner():
        nonlocal x
        x += 1
        return lambda: x
    print(inner()(), (lambda *a, **k: (a, k))(1, z=2))
for _ in range(3): main()
`

const regcheckProgramOutput = "15812 [(1, {'b': 2}), (1, [2, 3]), (4, None), ('s', 1), (None, 1)]\n" +
	"[0, 2, 4, 6, 8] [1, 9] [0, 2, 4, 3] [0, 0, 1, 1, 2, 2]\n" +
	"16 [1, 3, 5]\n2 ((1,), {'z': 2})\n"

// regcheckReports runs src and returns what the checker reports. broken is a row of the
// table that is taken for empty.
func regcheckReports(t *testing.T, broken, src string) (out string, reports []string) {
	t.Helper()
	var mu sync.Mutex
	fail := regcheckFail
	regcheckFail = func(report string) {
		mu.Lock()
		defer mu.Unlock()
		if len(reports) < 1000 {
			reports = append(reports, report)
		}
	}
	regcheckBroken = broken
	defer func() { regcheckFail, regcheckBroken = fail, "" }()
	out, _, _ = runOrochi(src)
	return out, reports
}

// TestRegcheck checks that the loops do to the registers what the table says, and that
// the checker sees where they do not: with a row of the table missing, it reports a
// difference.
func TestRegcheck(t *testing.T) {
	out, reports := regcheckReports(t, "", regcheckProgram)
	if want := strings.Repeat(regcheckProgramOutput, 3); out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	for _, r := range reports {
		t.Error(r)
	}
	for _, row := range strings.Fields(regcheckRows) {
		if _, reports := regcheckReports(t, row, regcheckProgram); len(reports) == 0 {
			t.Errorf("the checker does not see that %s is missing", row)
		}
	}
}

// regcheckRows are the operands of the operations of regcheckProgram, but for three that
// cannot be seen: GetIter reads the register that it writes, GetAwaitable mostly leaves
// the value as it is, and the instruction after a CheckFast reads the same variable.
const regcheckRows = `Add:r Add:w Subtract:r Subtract:w Multiply:r Multiply:w AddConst:r AddConst:w
	GetItem:r GetItem:w GetItemConst:r GetItemConst:w StoreItem:r LoadAttr:r LoadAttr:w LoadMethod:r LoadMethod:w
	StoreAttr:r Call:r Call:w CallKw:r CallKw:w CallEx:r CallEx:w ForIter:r ForIter:w GetIter:w
	Move:r Move:w LoadConst:w LoadGlobal:w BuildList:r BuildList:w BuildTuple:r BuildTuple:w BuildMap:r BuildMap:w
	BuildString:r BuildString:w UnpackSequence:r UnpackSequence:w UnpackEx:r UnpackEx:w JumpIfFalse:r
	FormatSimple:r FormatSimple:w FormatWithSpec:r FormatWithSpec:w ConvertValue:r ConvertValue:w Yield:r Yield:w
	Send:r Send:w GetAwaitable:r LoadSpecial:r LoadSpecial:w LoadSuperAttr:r LoadSuperAttr:w
	CheckExcMatch:r CheckExcMatch:w PushExcInfo:r PushExcInfo:w PopExcept:r MakeFunction:r MakeFunction:w ListAppend:r
	MapAdd:r DictUpdate:r DictMerge:r Return:r Raise:r MatchMapping:r MatchMapping:w MatchKeys:r MatchKeys:w
	GetLen:r GetLen:w Lt:r Gt:r Gt:w Ne:r Ne:w`
