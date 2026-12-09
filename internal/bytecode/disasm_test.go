package bytecode

import (
	"os"
	"testing"
)

func TestDisassembleGolden(t *testing.T) {
	co := validTestCode()
	want, err := os.ReadFile("testdata/disasm_simple.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := co.Disassemble(); got != string(want) {
		t.Fatalf("disassembly mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
}
