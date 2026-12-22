package randgen

import (
	"fmt"
	"strings"
)

// viewHelpers writes what reads and writes the global WX behind the back of
// the code that uses it by its name. A small function stops where STEP, BOX.v
// or ONES[1] is a Writer, whose operator then writes WX, the local variable kk
// of the caller or the function's name: the caller has to look at them again.
func (g *programGen) viewHelpers() {
	g.b.WriteString(`import sys as system
WX = 1
WY = 2
SPACE = globals()
ME = system.modules[__name__]
VALUES = SPACE.values()
ITEMS = SPACE.items()
def read():
    return WX
def write(v):
    global WX
    WX = v
    return v
def space():
    return globals()
def deep(n):
    return read() if n == 0 else deep(n - 1)
def uncompiled(v):
    global WX
    old = eval("WX")
    WX = v
    return old
def reader():
    while True:
        yield WX
READER = reader()
class Seen:
    @property
    def p(self):
        return WX
    def __call__(self):
        return WX
    def __add__(self, other):
        return (WX, other)
    def __getitem__(self, key):
        return (WX, key)
    def __contains__(self, key):
        return WX == key
    def __bool__(self):
        return bool(WX)
    def __len__(self):
        return 3 if WX else 0
    def __iadd__(self, v):
        global WX
        WX = v
        return self
    def __setitem__(self, key, v):
        global WX
        WX = v
SEEN = Seen()
class Writer:
    def __init__(self, v):
        self.v = v
    def __radd__(self, other):
        global WX
        if self.v is None:
            SPACE['stepped'] = first if SPACE['stepped'] is second else second
        elif self.v == 's':
            names = system._getframe(2).f_locals
            if 'kk' in names:
                names['kk'] = 1000 + other
        else:
            WX = self.v
        return 1
class Box:
    def __init__(self, v):
        self.v = v
STEP = 1
BOX = Box(1)
ONES = [1, 1, 1]
def stepped(a: int) -> int:
    return a + STEP
first = stepped
def second(a: int) -> int:
    return -a
def boxed(a: int, b: Box) -> int:
    return a + b.v
def itemed(a: int, xs: list[int]) -> int:
    return a + xs[1]

`)
}

var (
	readings = []string{
		"WX", "WX", "WX", "SPACE['WX']", "SPACE.get('WX')", "ME.WX", "getattr(ME, 'WX')", "vars(ME)['WX']", "ME.__dict__['WX']",
		"read()", "deep(2)", "space()['WX']", "eval('WX')", "eval('(WX, WY)')", "eval('WX', SPACE)", "dict(SPACE)['WX']", "{**SPACE}['WX']",
		"(SPACE | {})['WX']", "SPACE.copy()['WX']", "[v for k, v in list(ITEMS) if k == 'WX']", "any([v is WX for v in list(VALUES)])",
		"('WX', WX) in ITEMS", "'WX' in SPACE", "SEEN.p", "SEEN()", "SEEN + 1", "SEEN[2]", "(3 in SEEN)", "(1 if SEEN else 0)", "len(SEEN)",
		"next(READER)", "(lambda: WX)()", "f'{WX}'", "[WX for _ in range(2)]", "max((1, 2), key=lambda z: (WX == z, z))", "SPACE.setdefault('WX', 5)", "WY",
		"kk", "kk", "stepped(3)", "boxed(4, BOX)", "itemed(5, ONES)",
	}
	writings = []string{
		"WX = %s", "WX = %s", "WX += 1", "WX = WX * 2 %% 1001", "WY = WX", "SPACE['WX'] = %s", "ME.WX = %s", "setattr(ME, 'WX', %s)", "vars(ME)['WX'] = %s",
		"write(%s)", "uncompiled(%s)", "SPACE.update(WX=%s)", "SPACE.update({'WX': %s})", "SPACE |= {'WX': %s}", "exec('WX = WX + 1')", "exec('WX = 7', SPACE)",
		"SPACE['STEP'] = Writer(%s); stepped(1); SPACE['STEP'] = 1", "SPACE['STEP'] = Writer(%s); WY = stepped(2); SPACE['STEP'] = 1",
		"setattr(BOX, 'v', Writer(%s)); WY = boxed(2, BOX); setattr(BOX, 'v', 1)", "ONES[1] = Writer(%s); WY = itemed(3, ONES); ONES[1] = 1",
		"space()['WX'] = %s", "SEEN += %s", "SEEN[0] = %s", "[WX := %s]", "WX, WY = WY, %s", "SPACE['WX'], WY = %s, WX",
	}
)

// stopLoop writes a loop that calls a small function, which stops in some
// rounds and then writes what the loop has in variables (see Writer).
func (g *programGen) stopLoop() {
	r := g.r
	out, i := g.fresh("v"), g.fresh("i")
	name := ""
	if r.chance(60) {
		name = g.fresh("w")
		g.line("def %s():", name)
		g.ind++
		g.line("global WX")
	}
	g.line("%s = []", out)
	g.line("WX = 0")
	g.line("kk = 0")
	g.line("s = 0")
	g.line("for %s in range(%d):", i, 5+r.intn(30))
	g.ind++
	next := []string{i, i, "WX + 1", i + " * 2"}[r.intn(4)]
	g.line("WX = %s", next)
	g.line("kk = %s", i)
	for range 1 + r.intn(2) {
		set, call, reset := "SPACE['STEP'] = Writer(%s)", "stepped(%s)", "SPACE['STEP'] = 1"
		switch r.intn(4) {
		case 0:
			set, call, reset = "setattr(BOX, 'v', Writer(%s))", "boxed(%s, BOX)", "setattr(BOX, 'v', 1)"
		case 1:
			set, call, reset = "ONES[1] = Writer(%s)", "itemed(%s, ONES)", "ONES[1] = 1"
		}
		if strings.HasPrefix(call, "stepped") && r.chance(50) {
			// The second call is of the function that the first one put there.
			// Only a loop that starts with the first function calls it directly.
			call = []string{"stepped(%s) * 3 - stepped(kk)", "stepped(stepped(%s))"}[r.intn(2)]
			reset += "; SPACE['stepped'] = first"
		}
		value := []string{i + " + 1000", i + " + 1000", "WX * 3", "0.5", "'text'", "2**64", "None", "None", "'s'", "'s'"}[r.intn(10)]
		if value == "'text'" && next == "WX + 1" {
			value = "None"
		}
		g.line("if %s %% %d == %d:", i, 3+r.intn(5), r.intn(3))
		g.line("    "+set, value)
		g.line("n = "+call, []string{i, "WX", "kk", "7"}[r.intn(4)])
		g.line("%s", reset)
		switch r.intn(3) {
		case 0:
			g.line("%s.append((n, WX, kk))", out)
		case 1:
			g.line("s = s + kk + n")
			g.line("%s.append(WX)", out)
		default:
			g.line("%s.append(stepped(kk))", out)
			g.line("%s.append(WX)", out)
		}
	}
	g.ind--
	g.line("emit(%s, s, WX, kk)", out)
	if name != "" {
		g.ind--
		g.line("%s()", name)
	}
	g.line("SPACE['stepped'] = first")
}

// viewLoop writes a loop that uses WX by its name and in other ways, as code
// of the module or of a function.
func (g *programGen) viewLoop() {
	r := g.r
	if r.chance(35) {
		g.stopLoop()
		return
	}
	out := g.fresh("v")
	name := ""
	if r.chance(35) {
		name = g.fresh("w")
		g.line("def %s():", name)
		g.ind++
		g.line("global WX, WY, SPACE, SEEN")
	}
	g.line("%s = []", out)
	i, j := g.fresh("i"), g.fresh("i")
	put := func(e string) { g.line("%s.append(%s)", out, e) }
	value := func() string {
		return []string{i, i + " * 3", i + " * 3", i + " + 1000", i + " / 2", "2**62 + " + i, "'s'", "None", "WX"}[r.intn(9)]
	}
	write := func() {
		w := writings[r.intn(len(writings))]
		if strings.Contains(w, "%s") {
			w = fmt.Sprintf(w, value())
		} else {
			w = strings.ReplaceAll(w, "%%", "%")
		}
		if r.chance(25) {
			g.line("if %s %% %d == %d:", i, 2+r.intn(4), r.intn(3))
			g.line("    %s", w)
			return
		}
		g.line("%s", w)
	}
	statements := func(n int) {
		for range n {
			switch r.intn(9) {
			case 0, 1, 2:
				write()
			case 3:
				g.line("%s", []string{"del WX", "SPACE.pop('WX')", "del SPACE['WX']", "exec('del WX')"}[r.intn(4)])
				if r.chance(30) {
					g.line("try:")
					g.line("    %s.append(WX)", out)
					g.line("except NameError as e:")
					g.line("    %s.append(str(e))", out)
				}
				g.line("WX = %s", i)
			default:
				put(readings[r.intn(len(readings))])
			}
		}
	}
	g.line("try:")
	g.ind++
	g.line("WX = %d", r.intn(9))
	switch r.intn(5) {
	case 0:
		g.line("%s = 0", i)
		g.line("while %s < %d:", i, 5+r.intn(40))
		g.line("    %s += 1", i)
	case 1:
		g.line("for %s in %s:", i, []string{"[3, 1, 2, 5]", "(4, 2**63, 0.5, 1)", "list(range(12))"}[r.intn(3)])
	default:
		g.line("for %s in range(%d):", i, 5+r.intn(40))
	}
	g.ind++
	g.line("kk = %s", i)
	statements(1 + r.intn(4))
	if r.chance(35) {
		g.line("for %s in %s:", []string{j, j, "WX"}[r.intn(3)], []string{"range(4)", "(1, 2.5)", "range(2)"}[r.intn(3)])
		g.ind++
		statements(1 + r.intn(3))
		if r.chance(20) {
			g.line("if len(%s) %% 7 == 3:", out)
			g.line("    %s", []string{"break", "continue"}[r.intn(2)])
		}
		g.ind--
	}
	statements(1 + r.intn(3))
	g.ind -= 2
	g.line("except Exception as e:")
	g.line("    oops(e)")
	g.line("    WX = 1")
	if name != "" {
		g.line("emit(%s, WX, WY)", out)
		g.ind--
		g.line("%s()", name)
		return
	}
	g.line("emit(%s, WX, WY)", out)
}
