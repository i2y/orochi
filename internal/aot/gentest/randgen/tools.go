package randgen

import "strings"

// toolHelpers writes a class whose special methods turn a trace function or
// the events of a tool on, or off again (rt.switch): the instruction that
// calls such a method, and the code around it, then goes on under another
// regime than it began, at a known place and not by chance.
func (g *programGen) toolHelpers() {
	g.b.WriteString(`class Tool:
    def __init__(self, v):
        self.v = v
    def __contains__(self, key):
        switch()
        return self.v
    def __bool__(self):
        switch()
        return self.v
    def __len__(self):
        switch()
        return 3 if self.v else 0
    def __eq__(self, other):
        switch()
        return self.v
    def __ne__(self, other):
        switch()
        return self.v
    def __lt__(self, other):
        switch()
        return self.v
    def __gt__(self, other):
        switch()
        return self.v
    def __hash__(self):
        switch()
        return 7
    def __index__(self):
        switch()
        return 1 if self.v else 2
    def __iter__(self):
        switch()
        return iter((1, 2, 3))
    def __getattr__(self, name):
        switch()
        if name[0] == '_':
            raise AttributeError(name)
        return (name, self.v)
    @property
    def p(self):
        switch()
        return self.v
    @p.setter
    def p(self, value):
        switch()
        self.w = value
    def __getitem__(self, key):
        switch()
        return (self.v, 5)
    def __setitem__(self, key, value):
        switch()
        self.w = (key, value)
    def __delitem__(self, key):
        switch()
        self.w = key
    def __add__(self, other):
        switch()
        return ('add', other)
    def __radd__(self, other):
        switch()
        return ('radd', other)
    def __iadd__(self, other):
        switch()
        return ('iadd', other)
    def __neg__(self):
        switch()
        return 'neg'
    def __call__(self, *args, **kwargs):
        switch()
        return (args, len(kwargs))
    def __str__(self):
        switch()
        return 'yes' if self.v else 'no'
    def __format__(self, spec):
        switch()
        return 'yes' if self.v else 'no'
    def __enter__(self):
        switch()
        return 4
    def __exit__(self, *exc):
        switch()
        return self.v
    def plain(self, a):
        switch()
        return a if self.v else -a
YES = Tool(True)
NO = Tool(False)
def steps(t):
    for k in range(3):
        switch()
        yield k if t.v else -k

`)
}

var (
	toolValues = []string{
		"3 in T", "3 not in T", "not T", "not not T", "1 if T else 2", "1 if not T else 2", "1 if 3 in T else 2", "1 if 3 not in T else 2",
		"(T or 7) is T", "(T and 7) is T", "(T or U) is T", "(T and U) is U", "T == 3", "T != 3", "T < 3", "3 < T", "1 < T < 3", "1 if T == 3 else 2",
		"1 if T != 3 else 2", "T + 1", "1 + T", "-T", "T[2]", "T[1:2]", "T.x", "T.p", "len(T)", "bool(T)", "[*T]", "list(T)", "sum(T)", "max(T)",
		"T(4)", "T(4, b=5)", "T(*(1, 2))", "T(**{'b': 1})", "f'{T}'", "f'{T!s:>5}'", "str(T)", "'%s' % T", "[k for k in (1, 2, 3) if T]", "[k for k in (1, 2, 3) if not T]",
		"[k for k in (1, 2, 3) if k in T]", "[k for k in (1, 2, 3) if k not in T]", "[k for k in T]", "any(T for _ in range(2))", "all(T for _ in range(2))",
		"(10, 20, 30)[T]", "[10, 20, 30][T]", "{T: 1}[T]", "3 in [T]", "3 not in (1, T)", "[1, 2].count(T)", "hasattr(T, '_y')", "getattr(T, '_y', 6)",
		"T.plain(i)", "T.plain(i) + i", "list(steps(T))", "sum(k for k in steps(T))", "(lambda: 1 if T else 2)()", "(i, 3 in T, i)", "i + (1 if T else 2)",
		"[i, not T, i + 1]", "{'a': 3 not in T, 'b': i}", "sorted((3, 1, 2), key=lambda z: (T.v, switch(), z)[2])",
	}
	toolStatements = [][]string{
		{"n = 0", "while T:", "    n += 1", "    if n == 3:", "        break", "out.append(n)"},
		{"n = 0", "while not T:", "    n += 1", "    if n == 3:", "        break", "else:", "    n += 10", "out.append(n)"},
		{"n = 0", "while 3 not in T and n < 4:", "    n += 1", "out.append(n)"},
		{"try:", "    assert T", "    out.append('fine')", "except AssertionError:", "    out.append('failed')"},
		{"try:", "    assert 3 not in T, 'message'", "    out.append('fine')", "except AssertionError as e:", "    out.append(str(e))"},
		{"a, b, c = T", "out.append(a + b * c + i)"},
		{"for k in T:", "    out.append(k)"},
		{"for k in T:", "    if k in T:", "        continue", "    out.append(-k)"},
		{"for k in steps(T):", "    out.append(k + i)"},
		{"T[1] = i", "out.append(T.w)"},
		{"del T[i]", "out.append(T.w)"},
		{"T.p = i", "out.append(T.w)"},
		{"x = T", "x += i", "out.append(x)"},
		{"with T as w:", "    out.append(w)"},
		{"try:", "    with T as w:", "        raise ValueError(i)", "    out.append('caught')", "except ValueError as e:", "    out.append(str(e))"},
		{"match i:", "    case 1 if T:", "        out.append('one')", "    case _ if 3 not in T:", "        out.append('not in')", "    case _:", "        out.append('other')"},
		{"if T:", "    out.append('a')", "elif not U:", "    out.append('b')", "else:", "    out.append('c')"},
		{"if 3 in T or 3 not in U:", "    out.append('a')", "else:", "    out.append('b')"},
		{"if i > 2 and not T:", "    out.append('a')", "else:", "    out.append('b')"},
		{"s = s + (i if T else 1)", "out.append(s)"},
		{"switch()", "s += i * 2", "out.append(s)"},
	}
)

// toolLoop writes a loop with operations of Tool, as code of the module or of
// a function.
func (g *programGen) toolLoop() {
	r := g.r
	name := ""
	if r.chance(60) {
		name = g.fresh("t")
		g.line("def %s():", name)
		g.ind++
	}
	g.line("out = []")
	g.line("s = 0")
	g.line("try:")
	g.ind++
	if r.chance(15) {
		g.line("i = 0")
		g.line("while i < %d:", 4+r.intn(20))
		g.line("    i += 1")
	} else {
		g.line("for i in range(%d):", 4+r.intn(20))
	}
	g.ind++
	object := func(s string) string {
		a, b := "YES", "NO"
		if r.chance(50) {
			a, b = b, a
		}
		return strings.NewReplacer("T", a, "U", b).Replace(s)
	}
	for range 1 + r.intn(4) {
		if r.chance(40) {
			lines := object(strings.Join(toolStatements[r.intn(len(toolStatements))], "\n"))
			for _, l := range strings.Split(lines, "\n") {
				g.line("%s", l)
			}
			continue
		}
		g.line("out.append(%s)", object(toolValues[r.intn(len(toolValues))]))
	}
	g.ind -= 2
	g.line("except Exception as e:")
	g.line("    switch(False)")
	g.line("    oops(e)")
	g.line("switch(False)")
	g.line("emit(out, s)")
	if name != "" {
		g.ind--
		g.line("%s()", name)
	}
}
