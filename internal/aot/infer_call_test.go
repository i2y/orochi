package aot_test

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/aot"
)

// bindingProgram calls functions with the signatures of up to four parameters
// (and *args and **kwargs) with up to four positional arguments and up to
// three keywords, and prints for each call the def, the arguments and what
// the parameters got.
const bindingProgram = `import itertools

def signatures():
    # A default for the last ndef positional parameters, and for the
    # keyword-only ones that kwdef names.
    for npo, npl, nko in itertools.product(range(3), repeat=3):
        if npo + npl + nko > 4:
            continue
        for ndef in range(npo + npl + 1):
            for kwdef in itertools.product((False, True), repeat=nko):
                for star in (False, True):
                    for kws in (False, True):
                        names = 'abcd'
                        parts = []
                        for i in range(npo + npl):
                            n = names[i]
                            parts.append(f'{n}="d_{n}"' if i >= npo + npl - ndef else n)
                            if i == npo - 1:
                                parts.append('/')
                        if star:
                            parts.append('*args')
                        elif nko:
                            parts.append('*')
                        for i in range(nko):
                            n = names[npo + npl + i]
                            parts.append(f'{n}="d_{n}"' if kwdef[i] else n)
                        if kws:
                            parts.append('**kw')
                        shown = [names[i] for i in range(npo + npl + nko)]
                        if star:
                            shown.append('"(" + " ".join(args) + ")"')
                        if kws:
                            shown.append('"(" + " ".join(f"{k}={v}" for k, v in kw.items()) + ")"')
                        yield ', '.join(parts), ' + "," + '.join(shown) or '""'

calls = [(n, ks) for n in range(5) for k in range(4) for ks in itertools.permutations('abcdz', k)
         if k < 3 or ks[0] < ks[1]]
for sig, shown in signatures():
    ns = {}
    exec(f'def f({sig}): return {shown}', ns)
    f = ns['f']
    print('def', sig)
    for n, ks in calls:
        try:
            r = f(*[f'p{i}' for i in range(n)], **{k: 'k_' + k for k in ks})
        except TypeError:
            r = 'error'
        print(n, ' '.join(ks), r, sep='|')
`

// TestBindArgs compares the binding of arguments at compile time with that of
// the interpreter.
func TestBindArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	it := startProgramInterpreter(t, &stdout, &stderr)
	if err := it.Run(context.Background(), func(th *orochi.Thread) error { return th.Exec(bindingProgram) }); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	closeProgramInterpreter(t, it, &stderr)
	def, defs, calls, raising := "", 0, 0, 0
	var bound func(npos int, kwnames []string) (string, error)
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if line == "def" || strings.HasPrefix(line, "def ") {
			def = "def f(" + strings.TrimSpace(line[3:]) + "): pass\n"
			var err error
			if bound, err = aot.BoundArgs(def); err != nil {
				t.Fatal(err)
			}
			defs++
			continue
		}
		f := strings.SplitN(line, "|", 3)
		npos, err := strconv.Atoi(f[0])
		if err != nil || len(f) != 3 {
			t.Fatalf("the line %q", line)
		}
		got, err := bound(npos, strings.Fields(f[1]))
		if err != nil {
			t.Fatalf("%s: %v", def, err)
		}
		if got != f[2] {
			t.Errorf("%s with %d arguments and the keywords %q: %s, the interpreter gives %s", def, npos, f[1], got, f[2])
		}
		calls++
		if got == "error" {
			raising++
		}
	}
	if defs < 100 || calls-raising < 1000 || raising < 1000 {
		t.Errorf("%d signatures and %d calls, %d of which raise", defs, calls, raising)
	}
	t.Logf("%d signatures and %d calls, %d of which raise", defs, calls, raising)
}
