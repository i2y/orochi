package compiler

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/parser"
)

// A display of tens of thousands of items takes a bounded number of
// registers, as it takes a bounded stack in CPython (codegen_dict,
// codegen_subdict and starunpack_helper build it a piece at a time under
// _PY_STACK_USE_GUIDELINE), and the memory of compiling it does not grow
// with its items times its registers. Before, the temporaries of each item
// were never released: 2n+2 registers, and gigabytes to compile the 65536
// items of test_compile's test_big_dict_literal.
func TestBigDisplaysNeedBoundedRegisters(t *testing.T) {
	const n = 1 << 16
	items := func(f func(i int) string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(f(i))
		}
		return b.String()
	}
	// The memory is what compiling allocates in all, with the copies the
	// passes make of the instructions, not the peak: 128Ki instructions and
	// positions, and the constants of the items, come to about 250 MB, where
	// the register bitsets of every instruction came to many gigabytes.
	for _, tc := range []struct{ name, src string }{
		{"dict", "x = {" + items(func(i int) string { return fmt.Sprintf("%d:%d", i, i) }) + "}"},
		{"dict with unpacking", "x = {" + items(func(i int) string {
			if i%5000 == 4999 {
				return "**y"
			}
			return fmt.Sprintf("%d:%d", i, i)
		}) + "}"},
		{"list", "x = [" + items(func(i int) string { return fmt.Sprintf("f(%d)", i) }) + "]"},
		{"set", "x = {" + items(func(i int) string { return fmt.Sprintf("f(%d)", i) }) + "}"},
		{"f-string", "x = f'" + strings.ReplaceAll(items(func(i int) string { return "a{y}" }), ",", "") + "'"},
		{"list with unpacking", "x = [*y, " + items(func(i int) string { return fmt.Sprintf("f(%d)", i) }) + "]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod, exc := parser.ParseString([]byte(tc.src), "<test>", parser.Py_file_input, nil, nil)
			if exc != nil {
				t.Fatalf("%s: %s", exc.Type, exc.Msg)
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			co, exc := Compile(mod, "<test>", "exec", nil, 0, []byte(tc.src), nil)
			runtime.ReadMemStats(&after)
			if exc != nil {
				t.Fatalf("%s: %s", exc.Type, exc.Msg)
			}
			// CPython's co_stacksize for these is between 7 and 31.
			if co.NRegs > 40 {
				t.Errorf("co_stacksize is %d for %d items, want a small one", co.NRegs, n)
			}
			if got := after.TotalAlloc - before.TotalAlloc; got > 400<<20 {
				t.Errorf("compiling %d items allocated %d MB, want under 400 MB", n, got>>20)
			}
		})
	}
}
