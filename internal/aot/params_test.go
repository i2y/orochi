package aot_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aotprofile"
)

// profileOptions returns the options with the profile p. The hash of every
// function is "h", but for those whose name ends in _changed.
func profileOptions(p *aotprofile.Profile) aot.ProgramOptions {
	opts := unitProgramOptions()
	opts.Types = p
	opts.CodeHashes = func(path string, src []byte) (map[aot.FuncKey][]string, error) {
		hashes := make(map[aot.FuncKey][]string)
		class := ""
		for i, line := range strings.Split(string(src), "\n") {
			if name, ok := strings.CutPrefix(line, "class "); ok {
				class = strings.TrimRight(name, ":") + "."
			} else if line != "" && line[0] != ' ' {
				class = ""
			}
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "def "); ok {
				name = class + name[:strings.IndexByte(name, '(')]
				hash := "h"
				if strings.HasSuffix(name, "_changed") {
					hash = "other"
				}
				hashes[aot.FuncKey{QualName: name, FirstLineNo: i + 1}] = []string{hash}
			}
		}
		return hashes, nil
	}
	return opts
}

// recorded is the profile of app.py that the lines of calls describe: the
// function, the number of the calls and the types of the arguments.
func recorded(calls string) *aotprofile.Profile {
	p := &aotprofile.Profile{}
	byName := make(map[string]*aotprofile.Function)
	for _, line := range strings.Split(strings.TrimSpace(calls), "\n") {
		name, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		f := byName[name]
		if f == nil {
			f = &aotprofile.Function{Path: "app.py", Name: name, Hash: "h"}
			byName[name] = f
			p.Functions = append(p.Functions, f)
		}
		count, rest, _ := strings.Cut(rest, " ")
		call := aotprofile.Call{Args: make(map[string]string)}
		fmt.Sscan(count, &call.Count)
		for _, arg := range strings.Split(rest, "; ") {
			param, typ, _ := strings.Cut(arg, "=")
			call.Args[param] = typ
		}
		f.Calls = append(f.Calls, call)
	}
	return p
}

func pickSource(t *testing.T, src string, opts aot.ProgramOptions) *aot.Program {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.py")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := aot.PickProgram(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	return prog
}

// TestGuessedParams checks which types the parameters without annotations get
// from a profile. want has a line for each function: its signature, or - when
// it is rejected.
func TestGuessedParams(t *testing.T) {
	for _, test := range []struct{ name, src, calls, want string }{
		{"one type", `
def f(x, y):
    return x + y
`, "f 3 x=int; y=float", "f(x: int, y: float) -> float"},
		{"the most frequent", `
def f(x):
    return x + 1
`, "f 3 x=int\nf 9 x=float\nf 2 x=str", "f(x: float) -> float"},
		{"equal ones count together", `
def f(x):
    return x + 1
`, "f 9 x=str\nf 5 x=int\nf 5 x=int", "f(x: int) -> int"},
		{"more than an annotation", `
def f(x: float, y: int):
    return x + y
`, "f 3 x=int; y=int", "f(x: int, y: int) -> int"},
		{"an int past int64 is any object", `
def f(x):
    return x + 1
`, "f 3 x=bigint | int", "-"},
		{"a function that does not compile with the guess", `
def f(x, y, n: int):
    if n > 0:
        return y
    return x
`, "f 3 x=int; y=float; n=int", "f(x: object, y: object, n: int) -> object"},
		{"a call with another type, for any object", `
def same(x):
    return x
def f(x: float):
    return same(x)
`, "same 9 x=int", "same(x: object) -> object\nf(x: float) -> object"},
		{"a call with another type, which does not compile", `
def inc(x):
    return x + 1
def f(x: float):
    return inc(x)
def g(x: int):
    return inc(x)
`, "inc 9 x=int", "inc(x: int) -> int\n-\ng(x: int) -> int"},
		{"a call with another type for one of two", `
def f(x, n):
    if n == 0:
        return x
    return f(1.5, n - 1)
`, "f 9 x=int; n=int", "f(x: object, n: int) -> object"},
		{"a call with another type leaves nothing of the guess", `
def f(x: float):
    return x
def g(y: float):
    return f(y)
`, "f 9 x=int", "f(x: float) -> float\ng(y: float) -> float"},
		{"a call with another type in the module's code", `
def f(x):
    return x + 1
f(1.5)
`, "f 9 x=int", "f(x: int) -> int"},
		{"a caller of a function that does not compile with the guess", `
def g(x, y, n: int):
    if n > 0:
        return y
    return x
def f(a, n: int):
    g(1, 2.5, n)
    return a + 1
`, "g 3 x=int; y=float; n=int\nf 3 a=int; n=int", "g(x: object, y: object, n: int) -> object\nf(a: int, n: int) -> int"},
		{"recursion", `
def fib(n):
    return n if n < 2 else fib(n - 1) + fib(n - 2)
`, "fib 9 n=int", "fib(n: int) -> int"},
		{"items", `
def total(xs, i):
    t = 0.0
    for x in xs:
        t += x
    return t + xs[i]
`, "total 1 xs=list[float]; i=int", "total(xs: list[float], i: int) -> float"},
		{"items of several types", `
def total(xs):
    t = 0.0
    for x in xs:
        t += x
    return t
`, "total 1 xs=list[float | int]", "-"},
		{"a name that is no parameter and one that was never seen", `
def f(x, y):
    return x + 1
`, "f 1 x=int; z=int", "f(x: int, y: object) -> int"},
		{"self stays", `
class A:
    def f(self, n):
        return n + 1
`, "A.f 1 self=app.py:B; n=int", "A.f(self: __main__:A, n: int) -> int"},
		{"a name that is private to its class", `
class A:
    def f(self, __n):
        return __n + 1
`, "A.f 1 self=app.py:A; _A__n=int", "A.f(self: __main__:A, _A__n: int) -> int"},
		{"a function that changed", `
def f_changed(x):
    return x + 1
`, "f_changed 1 x=int", "-"},
		{"no entry", `
def f(x):
    return x + 1
`, "g 1 x=int", "-"},
	} {
		t.Run(test.name, func(t *testing.T) {
			prog := pickSource(t, test.src, profileOptions(recorded(test.calls)))
			var got []string
			for _, v := range prog.Modules[0].Report.Verdicts {
				if !v.Accepted {
					got = append(got, "-")
					continue
				}
				got = append(got, v.QualName+v.Func.Signature())
			}
			if strings.Join(got, "\n") != test.want {
				t.Errorf("picked\n%s\nwant\n%s\n%s", strings.Join(got, "\n"), test.want, prog)
			}
		})
	}
}

func TestStaleTypes(t *testing.T) {
	src := `
def moved(x):
    return x + 1
def f_changed(x):
    return x + 1
`
	p := recorded("moved 1 x=int\nf_changed 1 x=int\ngone 1 x=int")
	for _, f := range p.Functions {
		f.Line = 77
	}
	p.Functions = append(p.Functions, &aotprofile.Function{Path: "other.py", Name: "f", Hash: "h"})
	prog := pickSource(t, src, profileOptions(p))
	if got := fmt.Sprint(prog.Stale); got != "[{app.py f_changed 77} {app.py gone 77}]" {
		t.Errorf("the stale entries are %s", got)
	}
	requireAccepted(t, prog, "app.py", "moved")
	if !strings.Contains(prog.String(), "functions that changed since their types were recorded:\napp.py:77: f_changed\napp.py:77: gone\n") {
		t.Errorf("the report does not name the stale entries:\n%s", prog)
	}

	path := filepath.Join(t.TempDir(), "app.py")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := aot.PickProgram(path, profileOptions(recorded("moved 1 x=list["))); err == nil || !strings.Contains(err.Error(), `"list["`) {
		t.Errorf("a type that cannot be read: %v", err)
	}
}
