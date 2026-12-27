package gentest_test

import "testing"

// heldNamePrograms have loops that read variables of the module, which other
// code gives new values in the loop: the loop looks a variable up again only
// where it reads it before other code runs once more, and has to have the value
// of the moment of the read at each of them.
var heldNamePrograms = map[string]capturedProgram{
	"rebound": {src: `
from rt import emit
LIMIT = 3
STEP = 2
WORD = "w"
def bump(n):
    global LIMIT
    LIMIT += n
def step(n):
    global STEP, WORD
    STEP = n % 7
    WORD = WORD[-3:] + str(n)
def nothing(n):
    pass
def through(n):
    globals()["LIMIT"] = n
acts = {"bump": bump, "step": step, "nothing": nothing, "through": through}
def straight(items, n):
    s = 0
    for i in range(n):
        s += LIMIT
        acts["bump"](1)
        s += LIMIT * 2
        acts["bump"](2)
        acts["nothing"](2)
        acts["bump"](3)
        s = s * 3 % 100003 + LIMIT + STEP
    return s, LIMIT
def branches(items, n):
    s = 0
    for i in range(n):
        if i % 2:
            acts["bump"](i)
        else:
            s += 1
        s += LIMIT
        if i % 3 == 0:
            acts["step"](i)
            acts["bump"](1)
            t = LIMIT
        elif i % 3 == 1:
            acts["step"](i)
            t = 0
        else:
            t = STEP
        s = (s * 5 + t + STEP) % 100003
        if i % 5 == 4:
            acts["through"](i)
    return s, LIMIT, STEP, WORD
def head(items, n):
    s = 0
    while LIMIT < n:
        s = s * 7 % 100003 + 1
        acts["step"](s)
        acts["bump"](1 + STEP % 2)
    return s, LIMIT, WORD
def inner(items, n):
    s = 0
    for i in range(n):
        acts["step"](i)
        for j in range(4):
            s = (s * 3 + STEP * j + LIMIT) % 100003
        acts["bump"](1)
        for x in items:
            acts["nothing"](x)
            acts["bump"](x)
        s += LIMIT
    return s, LIMIT
def last(items, n):
    s = 0
    for i in range(n):
        s += STEP * 2 + LIMIT
        acts["bump"](1)
        acts["step"](i)
        if i == n - 2:
            break
    return s, LIMIT, STEP, WORD
def copied(items, n):
    s = 0
    for i in range(n):
        before = LIMIT
        acts["bump"](1)
        acts["nothing"](before)
        s = (s * 3 + before * 2 + i) % 100003
    return s, before, LIMIT
for n in 5, 90:
    for f in straight, branches, head, inner, last, copied:
        LIMIT = 3
        emit((f.__name__, f([1, 2], n)))
`, ran: []string{"straight", "branches", "head", "inner", "last", "copied"}},

	"errors": {src: `
from rt import emit
LIMIT = 3
def change(n):
    global LIMIT
    if n == 30:
        LIMIT = "text"
    elif n == 31:
        LIMIT = None
    elif n == 32:
        del LIMIT
    elif n == 40:
        LIMIT = 2.5
    elif n == 41:
        LIMIT = 10 ** 30
    else:
        LIMIT = n
def raises(n):
    global LIMIT
    LIMIT = n
    if n % 4 == 3:
        raise KeyError(n)
def nothing(n):
    pass
acts = {"change": change, "raises": raises, "nothing": nothing}
def types(n):
    s = 0
    errors = []
    for i in range(n):
        acts["nothing"](i)
        acts["change"](i)
        acts["nothing"](i)
        try:
            s = LIMIT * 2 + i
        except (TypeError, NameError) as e:
            errors.append((i, type(e).__name__, str(e)))
        acts["nothing"](s)
    return s, errors
def handled(n):
    s = 0
    for i in range(n):
        try:
            acts["nothing"](i)
            acts["raises"](i)
            acts["nothing"](i)
            s += LIMIT
        except KeyError as e:
            s = (s * 3 + LIMIT + e.args[0]) % 100003
        s += LIMIT * 2
    return s
def missing(n):
    s = 0
    for i in range(n):
        s += LIMIT * 2
        acts["nothing"](i)
        if i > 25:
            acts["change"](i + 1)
    return s
for f in types, handled:
    for n in 6, 60:
        LIMIT = 3
        emit((f.__name__, f(n)))
LIMIT = 3
try:
    missing(60)
except TypeError as e:
    emit(str(e))
LIMIT = 4
emit(missing(20))
`, ran: []string{"types", "handled", "missing"}},

	"stored": {src: `
from rt import emit
COUNT = 0
SCALE = 3
TABLE = {"SCALE": 1}
def store(n: int) -> int:
    global COUNT
    COUNT = n * 2
    return n
def read(n: int) -> int:
    return SCALE * n
def nothing(n):
    pass
def scale(n):
    global SCALE
    SCALE = n % 5 + 1
acts = {"nothing": nothing, "scale": scale}
def called(n: int):
    s = 0
    for i in range(n):
        acts["nothing"](i)
        store(i)
        s = (s * 3 + COUNT + SCALE) % 100003
        acts["scale"](i)
        acts["nothing"](i)
        s += read(i)
        store(s % 100)
        acts["nothing"](i)
        s += COUNT
    return s
def written(n: int):
    global COUNT
    for i in range(n):
        acts["nothing"](i)
        COUNT += i
        acts["scale"](COUNT)
        COUNT = COUNT * SCALE % 1009
        acts["nothing"](i)
    return COUNT
def dicts(n: int):
    g = globals()
    s = 0
    for i in range(n):
        acts["nothing"](i)
        d = g if i % 2 else TABLE
        d["SCALE"] = i
        s = (s * 3 + SCALE) % 100003
        acts["nothing"](i)
        s += SCALE
    return s
for n in 4, 70:
    COUNT, SCALE = 0, 3
    emit((called(n), written(n), dicts(n), COUNT, SCALE))
total = 0
for i in range(80):
    acts["scale"](i)
    acts["nothing"](i)
    total = (total * 3 + SCALE + COUNT) % 100003
    acts["nothing"](i)
    store(total)
    total += COUNT
emit((total, COUNT, SCALE))
`, ran: []string{"called", "written", "dicts"}},

	"moments": {src: `
from rt import emit
X = 3
Y = 5
def nothing(n):
    pass
class Prop:
    @property
    def turn(self):
        global X
        X += 1
        return X
class Key:
    def __init__(self, n):
        self.n = n
    def __hash__(self):
        return 7
    def __eq__(self, other):
        global X
        X = X * 2 % 1009
        return self.n == other.n
class With:
    def __enter__(self):
        global X
        X += 10
        return X
    def __exit__(self, *exc):
        global X, Y
        X += 100
        Y += 1
        return True
class Add:
    def __add__(self, other):
        global X
        X += other
        return other
def steps(n):
    global X
    for i in range(n):
        X = i * 5
        yield i
def store(n):
    global X
    X = n
def outer_store(n):
    store(n + 1)
    return n
acts = {"nothing": nothing, "store": store, "outer": outer_store}
def call(n):
    s = 0
    for i in range(n):
        acts["store"](i)
        s = (s * 3 + X) % 100003
        acts["outer"](i)
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
    return s
def prop(n):
    s = 0
    p = [Prop()][0]
    for i in range(n):
        t = p.turn
        s = (s * 3 + X) % 100003
        t = p.turn
        acts["nothing"](t)
        s = (s * 3 + X + t) % 100003
    return s
def lookup(n):
    s = 0
    d = {Key(1): 1, Key(2): 2}
    k = Key(2)
    for i in range(n):
        t = d[k]
        s = (s * 3 + X) % 100003
        t = k in d
        s = (s * 3 + X) % 100003
        d[k] = i
        acts["nothing"](t)
        s = (s * 3 + X) % 100003
    return s
def generator(n):
    s = 0
    for i in steps(n):
        s = (s * 3 + X) % 100003
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
    return s, X
def managed(n):
    s = 0
    w = With()
    for i in range(n):
        with w as t:
            s = (s * 3 + X + t) % 100003
            acts["nothing"](i)
            if i % 3 == 2:
                raise KeyError(i)
            s = (s * 3 + X) % 100003
        s = (s * 3 + X + Y) % 100003
    return s
def added(n):
    s = 0
    a = [Add()][0]
    for i in range(n):
        t = a + i
        s = (s * 3 + X) % 100003
        a += 0
        a = [Add()][0]
        t = a + 1
        acts["nothing"](t)
        s = (s * 3 + X) % 100003
    return s
def executed(n):
    s = 0
    for i in range(n):
        exec("X = 2")
        s = (s * 3 + X) % 100003
        exec("global X; X = %d" % i)
        s = (s * 3 + X) % 100003
        exec("X += 1; Y = X", globals())
        acts["nothing"](i)
        s = (s * 3 + X + Y) % 100003
    return s
def through(n):
    s = 0
    for i in range(n):
        globals()["X"] = i
        s = (s * 3 + X) % 100003
        globals().update(X=i + 1, Y=i)
        s = (s * 3 + X + Y) % 100003
        globals()["X"] = 2
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
    return s
def many(n):
    s = 0
    for i in range(n):
        globals()["new%d" % i] = i
        s = (s * 3 + X) % 100003
        acts["store"](i)
        globals()["other%d" % i] = i
        s = (s * 3 + X) % 100003
    return s
def deleted(n):
    global X
    s = 0
    errors = []
    for i in range(n):
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
        acts["nothing"](i)
        if i % 9 == 8:
            del X
            try:
                s += X
            except NameError as e:
                errors.append(str(e))
            X = i
    return s, errors
def behind(n):
    s = 0
    for i in range(n):
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
        acts["nothing"](i)
        if i == n - 2:
            globals().pop("X")
            acts["nothing"](i)
        s = (s * 3 + X) % 100003
    return s
def nested(n):
    s = 0
    for i in range(n):
        acts["nothing"](i)
        for j in range(3):
            store(i * j)
            s = (s * 3 + X) % 100003
        outer_store(i)
        s = (s * 3 + X) % 100003
        for j in range(3):
            acts["nothing"](j)
            outer_store(j)
        s = (s * 3 + X) % 100003
    return s
def frames(n):
    import sys
    s = 0
    for i in range(n):
        sys._getframe().f_globals["X"] = i
        s = (s * 3 + X) % 100003
        sys._getframe().f_globals["X"] = i + 1
        acts["nothing"](i)
        s = (s * 3 + X) % 100003
    return s
def traced(n):
    import sys
    s = 0
    def trace(frame, event, arg):
        global X
        if event == "line" and frame.f_code.co_name == "traced":
            X += 1
        return trace
    for i in range(n):
        acts["nothing"](i)
        if i == n // 2:
            sys.settrace(trace)
            sys._getframe().f_trace = trace
        s = (s * 3 + X) % 100003
        if i == n // 2 + 2:
            sys.settrace(None)
        s = (s * 3 + X) % 100003
    return s, X
FUNCTIONS = (call, prop, lookup, generator, managed, added, executed, through, many, deleted, nested, frames, traced)
for n in 5, 70:
    for f in FUNCTIONS:
        X, Y = 3, 5
        emit((f.__name__, f(n), X, Y))
    X = 3
    try:
        emit(behind(n))
    except NameError as e:
        emit(str(e))
X = 3
def shadowed(n):
    s = 0
    for i in range(n):
        acts["nothing"](i)
        s = (s * 3 + len("abc") + X) % 100003
        if i == n - 10:
            globals()["len"] = lambda x: 50
        s = (s * 3 + len("abc") + X) % 100003
        if i == n - 5:
            del globals()["len"]
        acts["nothing"](i)
        s = (s * 3 + len("abc") + X) % 100003
    return s
emit(shadowed(90))
emit(shadowed(90))
`, ran: []string{"call", "prop", "lookup", "generator", "executed", "through", "many", "nested", "frames"}},
	// The functions depend on the values of variables that the loops read.
	"constants": {src: `
from rt import emit
WIDTH, LIMIT, NAME = 7, 40, "n"
here = globals()
steps = 0
def place(x: int, y: int) -> int:
    return y * WIDTH + x % LIMIT
def placed(n: int) -> int:
    s = 0
    for i in range(n):
        s += place(i, s)
    return s
def nothing(n):
    pass
def change(n):
    here["WIDTH"] = 7 + n % 3
def back(n):
    here["WIDTH"] = 7
def reads(n, act):
    total = 0
    for y in range(n):
        for x in range(60):
            total += x * WIDTH + y
            if total > LIMIT * 1000:
                total -= LIMIT
        yield total, place(y, total)
        act(y)
def counts(n, act):
    global steps
    for y in range(n):
        for x in range(60):
            steps += x % LIMIT + WIDTH
        yield steps, place(y, steps)
        act(y)
def within(n, act):
    total = 0
    for y in range(n):
        total = total * 3 % 100003 + place(y, 2) * WIDTH
        act(y)
        total += WIDTH
    yield total
emit(placed(9)) # from here on compiled code depends on the values
FUNCTIONS = reads, counts, within
for n in 5, 40:
    for act in nothing, change, back:
        for f in FUNCTIONS:
            emit((f.__name__, n, act.__name__, list(f(n, act)), WIDTH, steps))
total = 0
for i in range(300):
    total += i * WIDTH % LIMIT + place(i, total)
    if i == 200:
        change(i)
        WORD = NAME * 3
emit((total, WIDTH, WORD))
`, ran: []string{"reads", "counts", "within", "<module>"}},
	// Nothing changes the values, so the compiled code goes on depending on them.
	"kept constants": {src: `
from rt import emit
WIDTH, LIMIT = 7, 40
steps = 0
def place(x: int, y: int) -> int:
    return y * WIDTH + x % LIMIT
def placed(n: int) -> int:
    s = 0
    for i in range(n):
        s += place(i, s) % 1009
    return s
emit(placed(9))
def reads(n):
    total = 0
    for y in range(n):
        for x in range(60):
            total += (x * WIDTH + y) % LIMIT
        yield total, place(y, total)
def counts(n):
    global steps
    for y in range(n):
        for x in range(60):
            steps += x % LIMIT + WIDTH
        yield steps, place(y, steps)
for n in 5, 40:
    for f in reads, counts:
        emit((f.__name__, n, list(f(n)), placed(n), steps))
total = 0
for i in range(300):
    total += i * WIDTH % LIMIT + place(i, total) % 1009
emit((total, placed(9)))
`, ran: []string{"reads", "counts", "<module>"}, always: []string{"reads", "counts", "<module>"}},
}

// TestHeldNames runs heldNamePrograms as TestCapturedLoops runs its programs.
func TestHeldNames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	testLoopPrograms(t, heldNamePrograms)
}
