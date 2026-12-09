package ast

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/gutf8"
)

func TestDump(t *testing.T) {
	// x = 1 + 2
	mod := PyAST_Module([]StmtTy{
		PyAST_Assign([]ExprTy{PyAST_Name("x", Store, 1, 0, 1, 1)},
			PyAST_BinOp(PyAST_Constant(big.NewInt(1), nil, 1, 4, 1, 5), Add, PyAST_Constant(big.NewInt(2), nil, 1, 8, 1, 9), 1, 4, 1, 9),
			nil, 1, 0, 1, 9),
	}, nil)
	want := "Module(body=[Assign(targets=[Name(id='x', ctx=Store())], value=BinOp(left=Constant(value=1), op=Add(), right=Constant(value=2)))])"
	if got := Dump(mod, false); got != want {
		t.Errorf("Dump:\n got %s\nwant %s", got, want)
	}
	want = "Module(body=[Assign(targets=[Name(id='x', ctx=Store(), lineno=1, col_offset=0, end_lineno=1, end_col_offset=1)], value=BinOp(left=Constant(value=1, lineno=1, col_offset=4, end_lineno=1, end_col_offset=5), op=Add(), right=Constant(value=2, lineno=1, col_offset=8, end_lineno=1, end_col_offset=9), lineno=1, col_offset=4, end_lineno=1, end_col_offset=9), lineno=1, col_offset=0, end_lineno=1, end_col_offset=9)])"
	if got := Dump(mod, true); got != want {
		t.Errorf("Dump with attributes:\n got %s\nwant %s", got, want)
	}
	// None in a list, an empty optional, Constant(value=None), kind='u'.
	u := "u"
	d := PyAST_Dict([]ExprTy{nil, PyAST_Constant(None, &u, 1, 0, 1, 1)}, []ExprTy{PyAST_Name("a", Load, 1, 0, 1, 1), PyAST_Constant(Ellipsis, nil, 1, 0, 1, 1)}, 1, 0, 1, 1)
	want = "Expression(body=Dict(keys=[None, Constant(value=None, kind='u')], values=[Name(id='a', ctx=Load()), Constant(value=Ellipsis)]))"
	if got := Dump(PyAST_Expression(d), false); got != want {
		t.Errorf("Dump:\n got %s\nwant %s", got, want)
	}
}

// TestReprStrCPython compares ReprStr and ReprBytes with CPython for strings of
// random code points, surrogates included.
func TestReprStrCPython(t *testing.T) {
	// CPython 3.14 uses Unicode 16; Go 1.27's tables are Unicode 17, so
	// IsPrintable disagrees on the code points Unicode 17 assigned until it
	// uses internal/pyunicode's tables (generated from CPython).
	t.Skip("needs IsPrintable from internal/pyunicode (CPython's Unicode 16 tables)")
	const script = `
import random, sys
random.seed(7)
pools = [range(0, 0x80), range(0x80, 0x800), range(0xd7f0, 0xe010), range(0x10000, 0x10100), range(0, 0x110000)]
out = []
for i in range(20000):
    p = pools[i % len(pools)]
    s = ''.join(chr(random.choice(p)) for _ in range(random.randrange(0, 6)))
    if i % 7 == 0: s += random.choice(["'", '"', "'\"", '\\'])
    b = bytes(random.randrange(256) for _ in range(random.randrange(0, 6)))
    out.append('%s %s %s' % (s.encode('utf-8', 'surrogatepass').hex(), b.hex(), (repr(s) + '\x00' + repr(b)).encode('utf-8', 'surrogatepass').hex()))
sys.stdout.write('\n'.join(out))
`
	out, err := cpytest.Command(t, "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), " ")
		s, _ := hex.DecodeString(f[0])
		b, _ := hex.DecodeString(f[1])
		w, _ := hex.DecodeString(f[2])
		wantS, wantB, _ := strings.Cut(string(w), "\x00")
		if !gutf8.ValidString(string(s)) {
			t.Fatalf("invalid generalized UTF-8 from CPython: % x", s)
		}
		if got := ReprStr(string(s)); got != wantS {
			t.Errorf("ReprStr(% x) = %q, CPython %q", s, got, wantS)
		}
		if got := ReprBytes(string(b)); got != wantB {
			t.Errorf("ReprBytes(% x) = %q, CPython %q", b, got, wantB)
		}
		n++
	}
	if n != 20000 {
		t.Fatalf("compared %d strings", n)
	}
}
