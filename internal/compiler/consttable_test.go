package compiler

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestConstTableMergedCodeKeepsNoKey checks that a code object merged into
// an equal code constant leaves no key in the table. The key of a code
// constant is the object's address: once the merged object is collected,
// a code object compiled later can be allocated at the same address, and
// a key left for the merged one would give that object the index of the
// other constant (a class body compiled to the code of a generator
// expression that a call of all compiled twice).
func TestConstTableMergedCodeKeepsNoKey(t *testing.T) {
	tab := newConstTable()
	first := &bytecode.Code{Name: "<genexpr>", QualName: "f.<locals>.<genexpr>", FirstLineNo: 3}
	again := &bytecode.Code{Name: "<genexpr>", QualName: "f.<locals>.<genexpr>", FirstLineNo: 3}
	i := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: first})
	j := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: again})
	if i != j {
		t.Fatalf("equal code objects are the constants %d and %d, want one", i, j)
	}
	if len(tab.order) != 1 {
		t.Fatalf("the table has %d constants, want 1", len(tab.order))
	}
	if _, ok := tab.index[constKey(bytecode.Const{Kind: bytecode.ConstCode, Code: again})]; ok {
		t.Errorf("the address of the merged code object is a key of the table")
	}
	if len(tab.index) != len(tab.order) {
		t.Errorf("the table has %d keys for %d constants", len(tab.index), len(tab.order))
	}
	// The same object added again is still the one constant.
	if k := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: again}); k != i {
		t.Errorf("the merged code object added again is the constant %d, want %d", k, i)
	}
	// A code object that differs is a constant of its own.
	other := &bytecode.Code{Name: "<genexpr>", QualName: "f.<locals>.<genexpr>", FirstLineNo: 4}
	if k := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: other}); k == i {
		t.Errorf("a code object of another line is the constant %d of the first", k)
	}
}

// TestConstTableMergesOnlyEqualCode checks what code_richcompare compares:
// code objects that differ in an instruction, a position, a constant, a name
// or a handler are constants of their own.
func TestConstTableMergesOnlyEqualCode(t *testing.T) {
	mk := func() *bytecode.Code {
		return &bytecode.Code{
			Name: "<genexpr>", QualName: "f.<locals>.<genexpr>", FirstLineNo: 3,
			Consts:    []bytecode.Const{{Kind: bytecode.ConstFloat, Float: 0.0}, {Kind: bytecode.ConstStr, Str: "a"}},
			Names:     []string{"x"},
			Instrs:    []bytecode.Instr{{Op: bytecode.OpReturn, A: 1}},
			Positions: []bytecode.Position{{Line: 3, EndLine: 3, Col: 1, EndCol: 2}},
			Handlers:  []bytecode.Handler{{Start: 0, End: 1, Target: 2}},
		}
	}
	variants := map[string]func(*bytecode.Code){
		"instruction": func(c *bytecode.Code) { c.Instrs[0].A = 2 },
		"position":    func(c *bytecode.Code) { c.Positions[0].Col = 2 },
		"constant":    func(c *bytecode.Code) { c.Consts[1].Str = "b" },
		"negzero":     func(c *bytecode.Code) { c.Consts[0].Float = math.Copysign(0, -1) },
		"name":        func(c *bytecode.Code) { c.Names[0] = "y" },
		"handler":     func(c *bytecode.Code) { c.Handlers[0].Target = 3 },
		"flags":       func(c *bytecode.Code) { c.Flags = 1 },
		"nregs":       func(c *bytecode.Code) { c.NRegs = 4 },
	}
	for name, change := range variants {
		tab := newConstTable()
		i := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: mk()})
		other := mk()
		change(other)
		if j := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: other}); j == i {
			t.Errorf("code objects that differ in a %s are merged", name)
		}
	}
	tab := newConstTable()
	i := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: mk()})
	if j := tab.add(bytecode.Const{Kind: bytecode.ConstCode, Code: mk()}); j != i {
		t.Errorf("equal code objects are the constants %d and %d", i, j)
	}
	// A NaN differs from every other one, and so does code with one.
	nan := func() bytecode.Const {
		c := mk()
		c.Consts[0].Float = math.NaN()
		return bytecode.Const{Kind: bytecode.ConstCode, Code: c}
	}
	if i, j := tab.add(nan()), tab.add(nan()); j == i {
		t.Errorf("two code objects with a NaN are merged")
	}
}

// TestConstTableMergesInLargeTable checks the merge in a table that has more
// code constants than the scanned ones, which are indexed by name and line.
func TestConstTableMergesInLargeTable(t *testing.T) {
	tab := newConstTable()
	mk := func(name string, line int) bytecode.Const {
		return bytecode.Const{Kind: bytecode.ConstCode, Code: &bytecode.Code{Name: name, FirstLineNo: line}}
	}
	var idx []int
	for i := 0; i < 3*maxScannedCodes; i++ {
		idx = append(idx, tab.add(mk("f", i)))
	}
	for i := 0; i < 3*maxScannedCodes; i++ {
		if j := tab.add(mk("f", i)); j != idx[i] {
			t.Errorf("equal code of line %d is the constant %d, want %d", i, j, idx[i])
		}
		if j := tab.add(mk("g", i)); j == idx[i] {
			t.Errorf("code of another name merged at line %d", i)
		}
	}
	if len(tab.index) != len(tab.order) {
		t.Errorf("the table has %d keys for %d constants", len(tab.index), len(tab.order))
	}
}
