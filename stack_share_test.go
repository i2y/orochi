package orochi

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// TestNestedInterpretersStack nests interpreters, each with thousands of
// native calls on the stack. Before they shared the count of these, Go ended
// the process ("goroutine stack exceeds 1000000000-byte limit").
func TestNestedInterpretersStack(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
from concurrent import interpreters
C = '''
import sys
from concurrent import interpreters
sys.setrecursionlimit(10**9)
def f(n):
    if n:
        return sorted([1], key=lambda x: f(n - 1))
    if N < 100:
        i = interpreters.create()
        i.prepare_main(C=C, N=N + 1)
        i.exec(C)
f(4000)
'''
N = 0
try:
    exec(C)
except interpreters.ExecutionFailed as e:
    print(str(e), flush=True)
# The interpreter that made them has its whole count again.
def g(n):
    return sorted([n], key=lambda x: g(n - 1)) if n else 0
g(4000)
i = interpreters.create()
i.exec('def g(n): return sorted([n], key=lambda x: g(n - 1)) if n else 0\nimport sys; sys.setrecursionlimit(10**9); g(4000)')
print('end', flush=True)
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, it.stderr.String())
	}
	if got := it.stdout.String(); !strings.Contains(got, "RecursionError") || !strings.HasSuffix(got, "end\n") {
		t.Errorf("got %.300q", got)
	}
}

// TestNestedRunStack is the same for a host function that starts a Run,
// which has a count of its own.
func TestNestedRunStack(t *testing.T) {
	skipUnknownStack(t)
	var it *testInterpreter
	run := Func("run", func(th *Thread, args Args) (Object, error) {
		code, err := th.Str(args.Arg(0))
		if err != nil {
			return Object{}, err
		}
		th.Detach(func() { err = it.Exec(context.Background(), code) })
		return th.NewInt(0), err
	})
	it = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{NewModule("host", Members{"run": run})} })
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
import host, sys
sys.setrecursionlimit(10**9)
depth = 0
C = '''
def f(n):
    if n:
        return sorted([1], key=lambda x: f(n - 1))
    global depth
    depth += 1
    if depth < 100:
        host.run(C)
f(4000)
'''
exec(C)
`)
	if err == nil || !strings.Contains(err.Error(), "RecursionError") {
		t.Errorf("got %v", err)
	}
}

func skipUnknownStack(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("orochi does not know the size of the stack here")
	}
}

// TestNativeStackSize makes few native calls that need much stack each. Go
// ended the process before orochi looked at the size of the stack.
func TestNativeStackSize(t *testing.T) {
	skipUnknownStack(t)
	for _, c := range []struct{ name, code string }{
		{"select", `
import select
class F:
    def fileno(self):
        select.select([self], [], [], 0)
        return 0
F().fileno()
`},
		{"warning of the compiler", `
import warnings
warnings.simplefilter('always')
src = '-' * 2500 + '(1 is 1)'
n = 0
def show(msg):
    global n
    n += 1
    compile(src, 'x%d' % n, 'eval')
warnings._showwarnmsg = show
show(None)
`},
		{"warning of the parser", `
import warnings
warnings.simplefilter('always')
src = 'not ' * 4000 + '"\\d"'
n = 0
def show(msg):
    global n
    n += 1
    compile(src, 'x%d' % n, 'eval')
warnings._showwarnmsg = show
show(None)
`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "select" && runtime.GOOS == "windows" {
				t.Skip("select takes sockets only")
			}
			it := startTestInterpreter(t, nil)
			defer closeTestInterpreter(t, it)
			err := it.Exec(context.Background(), "import sys\nsys.setrecursionlimit(10**9)\n"+c.code)
			if err == nil || !strings.Contains(err.Error(), "RecursionError") {
				t.Errorf("got %v", err)
			}
			// The interpreter works as before.
			if err := it.Exec(context.Background(), "assert sorted([2, 1], key=lambda x: x) == [1, 2]"); err != nil {
				t.Error(err)
			}
		})
	}
}
