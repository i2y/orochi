package vm

import "testing"

// Tests of the parts of Python/codegen.c, Python/compile.c and
// Python/pythonrun.c of CPython 3.14.6 that the compiler follows: the
// warnings of the code generator, the inlined calls of all, any and tuple
// with a generator expression, the limit of nested blocks, and the context
// of the errors of the parser and the compiler.

// TestCodegenNestedBlockLimit checks the number of blocks that can be
// nested (CO_MAXBLOCKS) against CPython 3.14: loops, with, try and except,
// async blocks, and the stop-iteration block of generators and coroutines.
//
// CPython 3.14.6 crashes (label_exception_targets) when with blocks are
// nested past the limit with more than a pass in the body, and when
// comprehensions are: TestCodegenNestedBlockLimitWithoutOracle covers those.
func TestCodegenNestedBlockLimit(t *testing.T) {
	checkSameAsCPython(t, `def build(kind, n, pre, async_):
    ind = 1
    out = ['%sdef f(y):' % ('async ' if async_ else '')]
    stack = []
    def add(s): out.append(' ' * ind + s)
    for i in range(n):
        if kind == 'while': add('while y:'); ind += 1
        elif kind == 'for': add('for i%d in y:' % i); ind += 1
        elif kind == 'with': add('with y:'); ind += 1
        elif kind == 'try': add('try:'); ind += 1; stack.append(('except E: pass', ind-1))
        elif kind == 'tryfin': add('try:'); ind += 1; stack.append(('finally: pass', ind-1))
        elif kind == 'handler': add('try:'); add(' pass'); add('except E:'); ind += 1
        elif kind == 'handleras': add('try:'); add(' pass'); add('except E as e:'); ind += 1
        elif kind == 'exceptstar': add('try:'); add(' pass'); add('except* E:'); ind += 1
        elif kind == 'finally': add('try:'); add(' pass'); add('finally:'); ind += 1
        elif kind == 'asyncfor': add('async for i%d in y:' % i); ind += 1
        elif kind == 'asyncwith': add('async with y:'); ind += 1
    add(pre)
    for s, i2 in reversed(stack):
        ind = i2
        add(s)
    return '\n'.join(out) + '\n'
def limit(kind, pre, async_=False):
    for n in range(1, 26):
        try:
            compile(build(kind, n, pre, async_), 's', 'exec')
        except SyntaxError as e:
            if 'nested blocks' in e.msg: return (n, e.lineno)
            return 'other: %s' % e.msg
    return None
for kind in ['while', 'for', 'with', 'try', 'handler', 'handleras', 'exceptstar']:
    for pre in ['pass', 'z = [v for v in y]', 'return', 'yield', 'with y: pass']:
        # CPython 3.14.6 crashes when with blocks past the limit hold more than a pass.
        if kind == 'with' and pre != 'pass': continue
        print(kind, repr(pre), limit(kind, pre))
for kind in ['asyncfor', 'asyncwith', 'for', 'while', 'with']:
    for pre in (['pass'] if kind in ('asyncwith', 'with') else ['pass', 'z = [v async for v in y]', 'await y']):
        print('async', kind, repr(pre), limit(kind, pre, True))
for n in range(1, 40):
    src = 'def f(y):\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'yield 1\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('genfor limit', n, e.lineno); break
for n in range(1, 40):
    src = 'class C:\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('classfor limit', n, e.lineno); break
for n in range(1, 40):
    src = ''.join(' ' * (i) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('modulefor limit', n, e.lineno); break
`)
}

// TestCodegenNestedBlockLimitWithoutOracle checks the limit of nested blocks
// where CPython 3.14.6 itself crashes, so that the checks follow the rule of
// _PyCompile_PushFBlock instead: at most CO_MAXBLOCKS (21) blocks are open at
// once in a code unit, a coroutine holds one of them for its StopIteration
// handler, an async comprehension pushes one while it runs, and the 22nd
// block is a SyntaxError "too many statically nested blocks" at the line of
// the block that overflows.
func TestCodegenNestedBlockLimitWithoutOracle(t *testing.T) {
	out, errOut, status := runOrochi(`MSG = 'too many statically nested blocks'
def result(src):
    try:
        compile(src, 's', 'exec')
    except SyntaxError as e:
        return (e.msg, e.lineno)
    return None
checks = 0
bad = []
def check(label, make, base, line_of):
    # make(n) is a source with n nested blocks, of which base are open
    # already; blocks past the 21st fail, on line_of(n).
    global checks
    checks += 1
    for n in range(1, 26):
        got = result(make(n))
        want = None if n + base <= 21 else (MSG, line_of(n))
        if got != want:
            bad.append((label, n, got, want))
            return
def never(label, make):
    global checks
    checks += 1
    for n in range(1, 26):
        got = result(make(n))
        if got is not None:
            bad.append((label, n, got, None))
            return
def withs(n, body, async_):
    kw = 'async ' if async_ else ''
    out = ['%sdef f(y):' % kw]
    for i in range(n):
        out.append(' ' * (i + 1) + '%swith y:' % kw)
    out.append(' ' * (n + 1) + body)
    return '\n'.join(out) + '\n'
for body in ['pass', 'x = 1', 'return', 'return 1', 'y.append(2)', 'x = [v for v in y]', 'for z in y: pass']:
    # The overflowing block is the 22nd, on line 23: the def is on line 1.
    # A for in the body is one more block than the others.
    extra = 1 if body.startswith('for') else 0
    check('with ' + body, lambda n, b=body: withs(n, b, False), extra, lambda n: 23)
    # A coroutine keeps one block for its StopIteration handler.
    check('async with ' + body, lambda n, b=body: withs(n, b, True), 1 + extra, lambda n: 22)
def comp(n, template):
    s = 'v'
    for i in range(n):
        s = template % s
    return 'async def f(y):\n    return %s\n' % s
# Async comprehensions nested in the element, in the iterable of a later generator, in a condition.
check('async comprehension', lambda n: comp(n, '[%s async for v in y]'), 1, lambda n: 2)
# (The second generator pushes its block after its iterable: the innermost level holds two.)
check('async comprehension, later iterable', lambda n: comp(n, '[v async for a in y async for v in %s]'), 2, lambda n: 2)
check('async comprehension, condition', lambda n: comp(n, '[v async for v in y if %s]'), 1, lambda n: 2)
# The first iterable is evaluated before the block of its comprehension is open.
never('async comprehension, first iterable', lambda n: comp(n, '[v async for v in %s]'))
never('sync comprehension', lambda n: comp(n, '[%s for v in y]'))
never('sync comprehension, later iterable', lambda n: comp(n, '[v for a in y for v in %s]'))
# A generator expression has a code unit of its own: the count starts again.
never('generator expression', lambda n: comp(n, '(%s for v in y)'))
never('async generator expression', lambda n: comp(n, '(%s async for v in y)'))
def withcomp(n):
    k = n // 2
    out = ['async def f(y):']
    for i in range(k):
        out.append(' ' * (i + 1) + 'with y:')
    s = 'v'
    for i in range(n - k):
        s = '[%s async for v in y]' % s
    out.append(' ' * (k + 1) + 'return ' + s)
    return '\n'.join(out) + '\n'
# with blocks and async comprehensions count together: the 21st fails, on the line of the first overflowing comprehension.
check('async with and async comprehension', withcomp, 1, lambda n: n // 2 + 2)
print('checks', checks, 'bad', bad)
`)
	if status != 0 || errOut != "" {
		t.Fatalf("status %d, stderr %q", status, errOut)
	}
	if want := "checks 23 bad []\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}
