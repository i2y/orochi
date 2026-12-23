package gentest_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
)

// toolLoop is a loop that the generator compiles whatever the expression is
// that it evaluates.
const toolLoop = `

def s_%d(v):  # %s
    out = []
    n = 0
    for i in range(4):
        n += i * 3 + 1
        n ^= i << 2
        if n > 1000:
            n -= 1000
        out.append((%[2]s))
    return out, n
`

// TestToolsInMethods runs the operations of testdata/aot_tools.py of package
// vm in compiled loops. Their methods turn a trace function, a profile
// function or a monitoring tool on or off before they return, so that compiled
// code leaves in the middle of the loop, or the interpreter comes back to it.
// The first turn of a loop is always interpreted, and an operation calls up to
// three methods: a tool begins at the second to the sixth call.
func TestToolsInMethods(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	text, err := os.ReadFile("../../vm/testdata/aot_tools.py")
	if err != nil {
		t.Fatal(err)
	}
	head, rest, ok := strings.Cut(string(text), "EXPRESSIONS = \"\"\"\n")
	expressions, rest, end := strings.Cut(rest, "\"\"\"\n")
	// A copy of a code object has no compiled code.
	changes := strings.NewReplacer("\nFRESH = True\n", "\nFRESH = False\n", "\nSTARTS = (0,)\n", "\nSTARTS = (2, 3, 4, 5, 6)\n")
	changed := changes.Replace(head)
	if !ok || !end || !strings.Contains(changed, "\nFRESH = False\n") || !strings.Contains(changed, "\nSTARTS = (2,") {
		t.Fatal("aot_tools.py has no table of expressions, FRESH or STARTS")
	}
	var src strings.Builder
	src.WriteString(changed + "EXPRESSIONS = \"\"\n")
	n := 0
	for expression := range strings.Lines(expressions) {
		fmt.Fprintf(&src, toolLoop, n, strings.TrimSuffix(expression, "\n"))
		n++
	}
	src.WriteString(rest)
	results, err := progrun.Run([]progrun.Program{{Name: "tools", Src: src.String()}}, scriptOptions(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	r := results[0]
	t.Logf("%d expressions, %d of %d functions compiled, %d entries, %d stops", n, r.Accepted, r.Functions, r.Entries, r.Stops)
	if r.Failure != progrun.Same {
		t.Errorf("compiled and interpreted: %s", r.Explain())
	}
	// A line that starts with spaces is a way in which an operation gave
	// something else.
	for line := range strings.Lines(r.Want) {
		if strings.HasPrefix(line, "  ") {
			t.Errorf("interpreted: %s", line)
		}
	}
	if r.Entries < int64(10*n) {
		t.Errorf("compiled code ran only %d times", r.Entries)
	}
}
