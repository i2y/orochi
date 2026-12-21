package compiler

import (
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
