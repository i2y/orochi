package compiler

import (
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// storedBy compiles the function f with the statements body and returns its code
// and the names of the variables that an operation writes by itself.
func storedBy(t *testing.T, body string) (*bytecode.Code, []string) {
	t.Helper()
	src := "def f(a, b, c, g, args):\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
	co, ex := Compile(parseWithCPython(t, src, "exec"), "<test>", "exec", nil, 0, nil, nil)
	if ex != nil {
		t.Fatalf("%s: %s: %s", body, ex.Type, ex.Msg)
	}
	i := slices.IndexFunc(co.Consts, func(c bytecode.Const) bool { return c.Kind == bytecode.ConstCode && c.Code.Name == "f" })
	fn := co.Consts[i].Code
	var names []string
	for pc := range fn.Instrs {
		if in := &fn.Instrs[pc]; in.StoresVariable(len(fn.LocalsPlusNames)) {
			names = append(names, fn.LocalsPlusNames[in.A])
		}
	}
	return fn, names
}

// TestStoreVariable checks which statements have their OpMove taken out: only
// those whose operation can do the store in every way that leads to it, on its
// line and under its handler.
func TestStoreVariable(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"x = a + b", "x"},
		{"x = a @ b", "x"},
		{"x = -a", "x"},
		{"x = not a", "x"},
		{"x = a < b", "x"},
		{"x = a is not b", "x"},
		{"x = a in b", "x"},
		{"a += b", "a"},
		{"a **= b", "a"},
		{"x = g(a)", "x"},
		{"x = g(a, k=b)", "x"},
		{"x = g(*args)", "x"},
		{"x = a.g(b)", "x"},
		{"x = g(\n  a)", "x"},
		{"x = a[b]", "x"},
		{"x = a.g", "x"},
		{"for x in args: pass", "x"},
		{"for x in args:\n  g(x)\nelse: g(a)", "x"},
		{"return [x for x in args]", "x"},
		{"try: x = g(a)\nexcept: x = a + b", "x x"},
		// The value has another line than the store.
		{"x = \\\n  a + b", ""},
		{"x = \\\n  g(a)", ""},
		{"x = \\\n  a[b]", ""},
		{"for x in \\\n  args: pass", ""},
		// The values of the loop go to several variables, or to none.
		{"for x, y in args: pass", ""},
		{"for a.x in args: pass", ""},
		{"for x in args: yield g(x)", "x"},
		{"x = a[b:c]", ""},
		// Another instruction reads the result too.
		{"x = y = g(a)", ""},
		{"g(x := a + b)", ""},
		// Another way leads to the store.
		{"x = c and g(a)", ""},
		{"x = c or a + b", ""},
		// The store has another handler than the operation.
		{"with a as x: pass", ""},
		{"x = g(a)\nwith a as x: b = g(x)", "x b"},
		// A comparison before the jump of a chain, and no local at all.
		{"x = a < b < c", ""},
		{"x = g(a)\nreturn lambda: x", ""},
		{"global x\nx = g(a)", ""},
		// The variable y of the comprehension is where f has its cell y.
		{"y = 1\nh = lambda: y\nreturn h, [y for b in args for y in [g(b)]]", "b"},
		{"return [y for b in args for y in [g(b)]]", "b y"},
		{"a.x = g(a)", ""},
	} {
		if fn, names := storedBy(t, tc.body); strings.Join(names, " ") != tc.want {
			t.Errorf("%s: the operations store %q, want %q\n%s", tc.body, names, tc.want, fn.Disassemble())
		}
	}
}

// TestSplitStores checks the code that has an OpMove for each store again: it is
// valid, no operation stores in it, and its instructions, handlers and positions
// are those of the code.
func TestSplitStores(t *testing.T) {
	fn, names := storedBy(t, `x = g(a)
for y in args:
    try:
        x += y
        z = a[y]
        y = b.real
        if x > b: continue
        c = x in b
    except ValueError as e:
        x = -a
    while x:
        x = g(x, k=y)
return x`)
	if want := "x y x z y c x x"; strings.Join(names, " ") != want {
		t.Fatalf("the operations store %q, want %q", names, want)
	}
	n := len(fn.Instrs)
	locals := len(fn.LocalsPlusNames)
	instrs, positions, handlers, index := bytecode.SplitStores(fn.Instrs, fn.Positions, fn.Handlers, locals, int32(locals+fn.NRegs))
	split := *fn
	split.Instrs, split.Positions, split.Handlers = instrs, positions, handlers
	split.NRegs++
	if err := bytecode.Validate(&split); err != nil {
		t.Fatalf("%v\n%s", err, split.Disassemble())
	}
	if len(instrs) != n+len(names) || bytecode.CountStores(instrs, locals) != 0 {
		t.Errorf("%d instructions with %d stores, want %d and 0", len(instrs), bytecode.CountStores(instrs, locals), n+len(names))
	}
	store := n
	for pc := range fn.Instrs {
		in, at := fn.Instrs[pc], int(index[pc])
		if instrs[at].Op != in.Op || positions[at] != fn.Positions[pc] {
			t.Errorf("instruction %d is %v at %d", pc, instrs[at], at)
		}
		if target, _ := bytecode.ControlFlow(&in); target >= 0 {
			if to, _ := bytecode.ControlFlow(&instrs[at]); to != int(index[target]) {
				t.Errorf("the jump %d goes to %d, want %d", pc, to, index[target])
			}
		}
		if !in.StoresVariable(locals) {
			continue
		}
		if got := bytecode.StoreIndex(fn.Instrs, locals, pc); got != store {
			t.Errorf("the store of %d has the index %d, want %d", pc, got, store)
		}
		if move := instrs[at+1]; move.Op != bytecode.OpMove || move.A != in.A || move.B != instrs[at].A || positions[at+1] != fn.Positions[store] {
			t.Errorf("after instruction %d comes %v", pc, move)
		}
		store++
	}
	for i, h := range fn.Handlers {
		if got := handlers[i]; got.Start != index[h.Start] || got.End != index[h.End] || got.Target != index[h.Target] {
			t.Errorf("handler %d is %v, was %v", i, got, h)
		}
	}
}
