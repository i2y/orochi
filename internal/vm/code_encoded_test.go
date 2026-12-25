package vm

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestCompiledFunctionsEncoded: the functions and classes of a module that was
// just compiled keep the encodings of their instructions and positions until
// they run and until somebody asks for a position, and give what the compiler
// made.
func TestCompiledFunctionsEncoded(t *testing.T) {
	g := newGILTest(t)
	check := func(src string) {
		t.Helper()
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
	}
	check(sharedCodeSource + "ns = {}\nexec(compiled, ns)\n")
	decoded := func() (instrs, positions []string) {
		walkTestCodeObjects(asCode(g.get("compiled")), func(co *PyCodeObject) {
			if co.code != nil {
				instrs = append(instrs, co.coQualname.goString())
			}
			if co.decodedPositions() != nil {
				positions = append(positions, co.coQualname.goString())
			}
		})
		return instrs, positions
	}
	instrs, positions := decoded()
	if want := []string{"<module>", "C"}; !slices.Equal(instrs, want) {
		t.Errorf("after the module ran, %v have instructions, want %v", instrs, want)
	}
	if want := []string{"<module>"}; !slices.Equal(positions, want) {
		t.Errorf("after the module ran, %v have positions, want %v", positions, want)
	}
	check(`
assert ns["f"](1, 2, 3, 0) == (3, [6]) and ns["f"]("", 2) is None
assert list(ns["g"](3)) == [0, 1, 2] and list(ns["h"]([1, 2])) == [2, 3]
`)
	if instrs, _ = decoded(); !slices.Equal(instrs, []string{"<module>", "f", "g", "h", "h.<locals>.<genexpr>", "C"}) {
		t.Errorf("after some functions ran, %v have instructions", instrs)
	}
	check("assert compare() > 35")
}

// TestCompiledPositionsOutOfRange: the positions that an AST gives can be ones
// that marshal does not encode, which the code then keeps as they are.
func TestCompiledPositionsOutOfRange(t *testing.T) {
	checkSameAsCPython(t, `
import ast, sys, traceback
for line, end, col, endcol in [(-5, -5, 3, 9), (3, 4, -7, -7), (7, 7, -2, 4), (-1, -1, -1, -1), (2, 2, -1, -1), (70000, 70001, 3000, 1)]:
    tree = ast.parse("def f():\n    return 1 // 0\n")
    for node in ast.walk(tree.body[0].body[0]):
        if hasattr(node, "lineno"):
            node.lineno, node.end_lineno, node.col_offset, node.end_col_offset = line, end, col, endcol
    try:
        co = compile(tree, "file", "exec")
    except ValueError as e:
        print(line, end, col, endcol, e)
        continue
    ns = {}
    exec(co, ns)
    try:
        ns["f"]()
    except ZeroDivisionError as e:
        print(line, end, col, endcol, e.__traceback__.tb_next.tb_lineno)
`)
	p := []bytecode.Position{{Line: 3, EndLine: 3, Col: 1, EndCol: 2}, {Line: -5, EndLine: -5, Col: -1, EndCol: -1}}
	con := &_PyCodeConstructor{code: make([]bytecode.Instr, 2), linetable: p, firstlineno: 3}
	if encode_code(con); con.encoded || con.codeEnc != "" {
		t.Error("a line of -5 was encoded")
	}
	p[1] = bytecode.Position{Line: -1, EndLine: -1, Col: -1, EndCol: -1}
	if encode_code(con); !con.encoded || !slices.Equal(marshal_decode_linetable(con.linetableEnc, 3), p) {
		t.Errorf("the positions %v do not come back", p)
	}
}

// TestEncodeLimits: the encodings of instructions and positions are those of
// binary.AppendVarint for numbers of every length, and marshal writes the
// shortest encoding whatever it has read.
func TestEncodeLimits(t *testing.T) {
	numbers := []int32{0, 1, -1, 63, 64, -64, -65, 8191, 8192, -8193, math.MaxInt32, math.MinInt32}
	var instrs []bytecode.Instr
	var positions []bytecode.Position
	var wantInstrs, wantPositions []byte
	prev := int64(7)
	for _, a := range numbers {
		for _, b := range numbers {
			for _, c := range numbers {
				instrs = append(instrs, bytecode.Instr{Op: bytecode.OpMove, Flags: uint8(a), A: a, B: b, C: c})
				wantInstrs = append(wantInstrs, byte(bytecode.OpMove), byte(a))
				p := bytecode.Position{Line: a, EndLine: b, Col: c, EndCol: a}
				positions = append(positions, p)
				for _, x := range []int64{int64(a), int64(b), int64(c)} {
					wantInstrs = binary.AppendVarint(wantInstrs, x)
				}
				for _, x := range []int64{int64(a) - prev, int64(b) - int64(a), int64(c), int64(a) - int64(c)} {
					wantPositions = binary.AppendVarint(wantPositions, x)
				}
				prev = int64(a)
			}
		}
	}
	if got := marshal_encode_code(nil, instrs); !bytes.Equal(got, wantInstrs) {
		t.Error("the encoding of the instructions differs")
	}
	if got := marshal_encode_positions(nil, positions, 7); !bytes.Equal(got, wantPositions) {
		t.Error("the encoding of the positions differs")
	}
	for data, want := range map[string]bool{"": true, "\x00": true, "\x00\x00\x02": true, "\x80\x01": true, "\x80\x00": false, "\x00\x81\x80\x00\x01": false} {
		if marshal_shortest(data) != want {
			t.Errorf("marshal_shortest(%q) is not %v", data, want)
		}
	}
	// 5 and -1 in two bytes each, where one does.
	co := newCodeObject()
	co.coConsts = PyTuple_New(0)
	co.setInstrsData("\x01\x00\x8a\x00\x81\x00\x00")
	co.setLinetableData("\x8a\x00\x00\x02\x02")
	co.code = marshal_decode_code(co.instrsData())
	if got := PyBytes_AS_STRING(marshal_code_bytes(co)); got != "\x01\x00\x0a\x01\x00" {
		t.Errorf("the instructions are written as %q", got)
	}
	if got := PyBytes_AS_STRING(marshal_linetable(co)); got != "\x0a\x00\x02\x02" {
		t.Errorf("the positions are written as %q", got)
	}
}

// TestStoresParametersBeforeFirstCall: AOTNewData makes the objects of a data
// class from its first call on, when its __init__ has not run and is encoded.
func TestStoresParametersBeforeFirstCall(t *testing.T) {
	g := newGILTest(t)
	for _, src := range []string{
		"from dataclasses import dataclass\n@dataclass\nclass P:\n    x: int\n    y: int = 2\ninit = P.__init__.__code__\nother = P.__repr__.__code__\n",
		"P(1)\n",
	} {
		if err := g.run(g.ts, src); err != "" {
			t.Fatal(err)
		}
		names := []*StrObject{PyUnicode_InternFromString(g.ts, "x"), PyUnicode_InternFromString(g.ts, "y")}
		init := asCode(g.get("init"))
		before := slices.Clone(init.code)
		if !init.storesParameters(names) {
			t.Errorf("after %q: __init__ does not store its parameters", src)
		}
		if init.storesParameters([]*StrObject{names[1], names[0]}) || init.storesParameters(names[:1]) || asCode(g.get("other")).storesParameters(names) {
			t.Errorf("after %q: another function stores the parameters", src)
		}
		if !slices.Equal(before, init.code) {
			t.Errorf("after %q: the instructions have changed", src)
		}
	}
}

// TestLivenessLimitBeforeFirstRun: the limit of the memory for the liveness of
// a code object (maxLivenessWords) holds for code that has not run, too.
func TestLivenessLimitBeforeFirstRun(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, "ns = {}\nexec('def f(a):\\n    return [a, a + 1, a + 2]\\n', ns)\ncode = ns['f'].__code__\n"); err != "" {
		t.Fatal(err)
	}
	large := asCode(g.get("code")) // never runs
	if large.code != nil {
		t.Fatal("the function has instructions before it runs")
	}
	if large.livenessTooLarge() {
		t.Error("a small function is too large")
	}
	n, framesize := large.ninstrs(), large.coFramesize
	defer func() { large.coFramesize = framesize }()
	large.coFramesize = large.coNlocalsplus + maxLivenessWords/n*64 + 64
	if !large.livenessTooLarge() {
		t.Error("the limit does not hold for a function that has not run")
	}
	if got := len(everyRegisterLive(large)); got != n {
		t.Errorf("the liveness is that of %d instructions, want %d", got, n)
	}
}
