package compiler

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/cpytest"
)

type oracleRequest struct {
	Source   string `json:"source"`
	Filename string `json:"filename"`
	Mode     string `json:"mode"`
	Flags    int    `json:"flags"`
	Optimize int    `json:"optimize"`
}

type oracleCode struct {
	Name            string        `json:"name"`
	QualName        string        `json:"qualname"`
	FirstLineNo     int           `json:"firstlineno"`
	ArgCount        int           `json:"argcount"`
	PosOnlyArgCount int           `json:"posonlyargcount"`
	KwOnlyArgCount  int           `json:"kwonlyargcount"`
	Flags           int           `json:"flags"`
	StackSize       int           `json:"stacksize"`
	SavedExceptions int           `json:"-"` // the PUSH_EXC_INFO of orochi's code
	Varnames        []string      `json:"varnames"`
	Cellvars        []string      `json:"cellvars"`
	Freevars        []string      `json:"freevars"`
	LocalsPlusNames []string      `json:"localsplusnames"`
	LocalsPlusKinds []int         `json:"localspluskinds"`
	Names           []string      `json:"names"`
	Docstring       any           `json:"docstring"`
	Lines           []int         `json:"lines"`
	HandlerShape    []int         `json:"handlershape"`
	LineSteps       [][2]int      `json:"linesteps"`
	Branches        [][3]int      `json:"branches"`
	Nested          []*oracleCode `json:"nested"`
}

type oracleReply struct {
	Codes    []*oracleCode `json:"codes"`
	Warnings []struct {
		Category string `json:"category"`
		Message  string `json:"message"`
		Filename string `json:"filename"`
		Lineno   int    `json:"lineno"`
	} `json:"warnings"`
	Error *struct {
		Type      string `json:"type"`
		Msg       string `json:"msg"`
		Lineno    int    `json:"lineno"`
		Offset    int    `json:"offset"`
		EndLineno int    `json:"end_lineno"`
		EndOffset int    `json:"end_offset"`
	} `json:"error"`
}

func oracleOne(t testing.TB, src, mode string) (*oracleReply, ast.ModTy) {
	t.Helper()
	req, _ := json.Marshal(oracleRequest{Source: hex.EncodeToString([]byte(src)), Filename: "<test>", Mode: mode})
	cmd := cpytest.Command(t, "-c", cpytest.ASTJSON)
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var ar struct {
		Tree  json.RawMessage `json:"tree"`
		Error any             `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &ar); err != nil {
		t.Fatal(err)
	}
	if ar.Error != nil {
		return &oracleReply{Error: &struct {
			Type      string `json:"type"`
			Msg       string `json:"msg"`
			Lineno    int    `json:"lineno"`
			Offset    int    `json:"offset"`
			EndLineno int    `json:"end_lineno"`
			EndOffset int    `json:"end_offset"`
		}{Type: "ParseError", Msg: fmt.Sprint(ar.Error)}}, nil
	}
	n, err := ast.FromJSON(ar.Tree)
	if err != nil {
		t.Fatal(err)
	}
	// Now compile the same source as code.
	cmd = cpytest.Command(t, "oracle.py")
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	out, err = cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var or oracleReply
	if err := json.Unmarshal(bytes.TrimSpace(out), &or); err != nil {
		t.Fatalf("oracle output: %v %q", err, out)
	}
	return &or, n.(ast.ModTy)
}

func orochiOracleCode(co *bytecode.Code) *oracleCode {
	nlocals := 0
	for nlocals < len(co.LocalsPlusKinds) && co.LocalsPlusKinds[nlocals]&CO_FAST_LOCAL != 0 {
		nlocals++
	}
	varnames := append([]string(nil), co.LocalsPlusNames[:nlocals]...)
	var cellvars, freevars []string
	for i, k := range co.LocalsPlusKinds {
		if k&CO_FAST_CELL != 0 && k&CO_FAST_FREE == 0 {
			cellvars = append(cellvars, co.LocalsPlusNames[i])
		}
		if k&CO_FAST_FREE != 0 {
			freevars = append(freevars, co.LocalsPlusNames[i])
		}
	}
	lineset := map[int]bool{}
	for _, p := range co.Positions {
		if p.Line >= 0 {
			lineset[int(p.Line)] = true
		}
	}
	var lines []int
	for x := range lineset {
		lines = append(lines, x)
	}
	sort.Ints(lines)
	kinds := make([]int, len(co.LocalsPlusKinds))
	for i, k := range co.LocalsPlusKinds {
		kinds[i] = int(k)
	}
	logical := map[[3]int32]int{}
	for _, h := range co.Handlers {
		lasti := int32(0)
		if h.Lasti {
			lasti = 1
		}
		logical[[3]int32{h.Target, h.Reg, lasti}] = int(lasti)
	}
	var bits []int
	for _, v := range logical {
		bits = append(bits, v)
	}
	sort.Ints(bits)
	shape := append([]int(nil), bits...)
	var nested []*oracleCode
	for _, x := range co.Consts {
		if x.Kind == bytecode.ConstCode {
			nested = append(nested, orochiOracleCode(x.Code))
		}
	}
	saved := 0
	for _, in := range co.Instrs {
		if in.Op == bytecode.OpPushExcInfo {
			saved++
		}
	}
	var doc any
	if co.Flags&CO_HAS_DOCSTRING != 0 && len(co.Consts) != 0 && co.Consts[0].Kind == bytecode.ConstStr {
		doc = co.Consts[0].Str
	}
	return &oracleCode{Name: co.Name, QualName: co.QualName, FirstLineNo: co.FirstLineNo,
		ArgCount: co.ArgCount, PosOnlyArgCount: co.PosOnlyArgCount, KwOnlyArgCount: co.KwOnlyArgCount,
		Flags: co.Flags, StackSize: co.NRegs, SavedExceptions: saved, Varnames: varnames, Cellvars: cellvars, Freevars: freevars,
		LocalsPlusNames: append([]string(nil), co.LocalsPlusNames...), LocalsPlusKinds: kinds,
		Names: append([]string(nil), co.Names...), Docstring: doc, Lines: lines, HandlerShape: shape,
		LineSteps: orochiLineSteps(co), Branches: orochiBranchLines(co), Nested: nested}
}

// orochiLineSteps is line_steps of oracle.py.
func orochiLineSteps(co *bytecode.Code) [][2]int {
	steps := make(map[[2]int]bool)
	step := func(from, to int) {
		if a, b := int(co.Positions[from].Line), int(co.Positions[to].Line); a != b {
			steps[[2]int{a, b}] = true
		}
	}
	first := bytecode.FirstTraceable(co.Instrs, co.Flags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0)
	for pc := range co.Instrs {
		if pc < first {
			continue
		}
		in := &co.Instrs[pc]
		switch {
		case isUnconditionalJump(in.Op):
			step(pc, int(in.A))
		case isConditionalJump(in.Op):
			step(pc, int(in.B))
		case in.Op == bytecode.OpForIter || in.Op == bytecode.OpSend:
			step(pc, int(in.C))
		}
		if !isUnconditionalJump(in.Op) && !isScopeExit(in.Op) {
			step(pc, pc+1)
		}
	}
	for _, h := range co.Handlers {
		for _, in := range co.Instrs[h.Start:h.End] {
			if in.Op != bytecode.OpNop && in.Op != bytecode.OpPushExcInfo {
				steps[[2]int{-2, int(co.Positions[h.Target].Line)}] = true
			}
		}
	}
	out := slices.Collect(maps.Keys(steps))
	slices.SortFunc(out, func(a, b [2]int) int { return slices.Compare(a[:], b[:]) })
	return out
}

// orochiBranchLines is branch_lines of oracle.py.
func orochiBranchLines(co *bytecode.Code) [][3]int {
	var out [][3]int
	line := func(pc int32) int { return int(co.Positions[pc].Line) }
	landing := func(pc int32, from int) int {
		for line(pc) == from {
			// A NOP can stand for operations on the stack, as do moves from
			// one temporary to another before a jump (the names of a pattern).
			next := pc
			for temp := int32(len(co.LocalsPlusNames)); co.Instrs[next].Op == bytecode.OpMove && co.Instrs[next].A >= temp && co.Instrs[next].B >= temp; {
				next++
			}
			if co.Instrs[next].Op == bytecode.OpJump {
				pc = next
			}
			if co.Instrs[pc].Op == bytecode.OpNop {
				pc++
			} else if co.Instrs[pc].Op == bytecode.OpJump {
				pc = co.Instrs[pc].A
			} else {
				break
			}
		}
		return line(pc)
	}
	for pc := range co.Instrs {
		in, pc := &co.Instrs[pc], int32(pc)
		switch in.Op {
		case bytecode.OpForIter:
			// The body begins with the store of the variable.
			body := pc + 1
			if locals := len(co.LocalsPlusNames); in.StoresVariable(locals) {
				body = int32(bytecode.StoreIndex(co.Instrs, locals, int(pc)))
			}
			out = append(out, [3]int{line(pc), line(body), -1})
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			out = append(out, [3]int{line(pc), landing(pc+1, line(pc)), landing(in.B, line(pc))})
		}
	}
	slices.SortFunc(out, func(a, b [3]int) int { return slices.Compare(a[:], b[:]) })
	return out
}

func eqAny(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	if av.IsValid() && bv.IsValid() && av.Kind() == reflect.Slice && bv.Kind() == reflect.Slice && av.Len() == 0 && bv.Len() == 0 {
		return true
	}
	return false
}

func diffOracle(prefix string, want, got *oracleCode) []string {
	var diffs []string
	cmp := func(field string, a, b any) {
		if !eqAny(a, b) {
			diffs = append(diffs, fmt.Sprintf("%s.%s: oracle %#v, got %#v", prefix, field, a, b))
		}
	}
	cmp("name", want.Name, got.Name)
	cmp("qualname", want.QualName, got.QualName)
	cmp("firstlineno", want.FirstLineNo, got.FirstLineNo)
	cmp("argcount", want.ArgCount, got.ArgCount)
	cmp("posonlyargcount", want.PosOnlyArgCount, got.PosOnlyArgCount)
	cmp("kwonlyargcount", want.KwOnlyArgCount, got.KwOnlyArgCount)
	cmp("flags", want.Flags, got.Flags)
	cmp("varnames", want.Varnames, got.Varnames)
	cmp("cellvars", want.Cellvars, got.Cellvars)
	cmp("freevars", want.Freevars, got.Freevars)
	cmp("localsplusnames", want.LocalsPlusNames, got.LocalsPlusNames)
	cmp("localspluskinds", want.LocalsPlusKinds, got.LocalsPlusKinds)
	cmp("names", want.Names, got.Names)
	cmp("docstring", want.Docstring, got.Docstring)
	cmp("lines", want.Lines, got.Lines)
	cmp("linesteps", want.LineSteps, got.LineSteps)
	cmp("branches", want.Branches, got.Branches)
	if len(want.Nested) != len(got.Nested) {
		diffs = append(diffs, fmt.Sprintf("%s.nested count %d != %d", prefix, len(want.Nested), len(got.Nested)))
	} else {
		for i := range want.Nested {
			diffs = append(diffs, diffOracle(fmt.Sprintf("%s/%s", prefix, want.Nested[i].Name), want.Nested[i], got.Nested[i])...)
		}
	}
	return diffs
}

// manyRegisters names the code objects of got that need more than twice the
// entries of CPython's stack and 8: a call clears the registers, and the
// collector scans them. An except or finally clause and a with statement may have
// one more each, for the exception that was handled before: the compactor takes it
// as live from the start of the code (liveness of internal/bytecode).
func manyRegisters(prefix string, want, got *oracleCode) []string {
	var many []string
	bound := 2*want.StackSize + 8 + got.SavedExceptions
	if got.StackSize > ReleaseRegistersFrom {
		// Its registers are not packed: a module with thousands of statements or
		// items, and the registers of the one that passed the number.
		bound += ReleaseRegistersFrom + 64
	}
	if got.StackSize > bound {
		many = append(many, fmt.Sprintf("%s: %d registers, CPython's stack has %d", prefix, got.StackSize, want.StackSize))
	}
	for i := range min(len(want.Nested), len(got.Nested)) {
		many = append(many, manyRegisters(prefix+"/"+want.Nested[i].Name, want.Nested[i], got.Nested[i])...)
	}
	return many
}

func TestOracleCorpus(t *testing.T) {
	corpus := []string{
		"x = 1\n",
		"x = 1\ny = x + 2\n",
		"def f(a, b=2, *args, c=3, **kw):\n    'doc'\n    return a + b\n",
		"class C:\n    'doc'\n    x = 1\n    def m(self):\n        return self.x\n",
		"for x in [1, 2]:\n    y = x\nelse:\n    z = 3\n",
		"while x:\n    break\nelse:\n    y = 1\n",
		"try:\n    x\nexcept Exception as e:\n    y = e\nfinally:\n    z = 1\n",
		"with open('x') as f:\n    pass\n",
		"g = (x for x in y)\n",
		"def outer():\n    x = 1\n    def inner():\n        return x\n    return inner\n",
		"x = (1, 2)\ny = [x, *x]\nz = {'a': 1, **x}\n",
		"a[1:2:3] = x\ndel a[1], a.b\n",
		"x = a if b else c\ny = not a and b or c\nz = 1 < 2 <= 3\n",
		"x = f(1, *a, b=2, **kw)\n",
		"def f(a, /, b, *, c):\n    return (a, b, c)\n",
		"def f():\n    yield 1\n    x = yield\n    yield from x\n",
		"async def f():\n    await x\n",
		"x = [i for i in y]\ny = {i for i in x}\nz = {i: i for i in x}\n",
		"try:\n    x\nexcept ValueError:\n    y\nexcept:\n    z\nelse:\n    w\n",
		"raise ValueError('x') from e\n",
		"assert x, 'bad'\n",
		"import os\nimport a.b as c\nfrom x import y as z\n",
		"x: int = 1\ny: str\n",
		"lambda x: x + 1\n",
		"@dec\ndef f():\n    pass\n",
		"class C(Base, metaclass=M):\n    pass\n",
		"def f():\n    try:\n        return 1\n    finally:\n        x = 2\n",
		"while x:\n    continue\n",
		// Small exit blocks and exits without a line are copied for each jump
		// to them, with the handlers around them.
		"def f(a, b, c):\n    assert ((a and b and c) if c\n       else (a\n       and ())), 'm'\n",
		"def f(a, b, c):\n    assert (a and b\n       and c), (a,\n       b)\n    return 1\n",
		"def f(a):\n try:\n  try:\n   if a: return 1\n  finally:\n   g()\n except E:\n  pass\n finally:\n  h()\n",
		"def f(a):\n for x in a:\n  with x:\n   if x: break\n   try: g()\n   except E: continue\n else: return 2\n",
		"async def f(a):\n async with a:\n  async for x in a:\n   try:\n    if x: return\n   finally:\n    await g()\n",
	}
	for _, src := range corpus {
		t.Run(fmt.Sprintf("case%d", len(src)), func(t *testing.T) {
			or, mod := oracleOne(t, src, "exec")
			if or.Error != nil {
				t.Skipf("CPython rejects: %+v", or.Error)
			}
			co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
			if ex != nil {
				t.Fatalf("compile error: %s: %s", ex.Type, ex.Msg)
			}
			if err := bytecode.Validate(co); err != nil {
				t.Fatal(err)
			}
			got := orochiOracleCode(co)
			diffs := diffOracle("<module>", or.Codes[0], got)
			for _, d := range diffs {
				t.Log(d)
			}
			if len(diffs) != 0 {
				t.Errorf("%d oracle differences", len(diffs))
			}
		})
	}
}

func diffHandlerShapeOracle(prefix string, want, got *oracleCode) []string {
	var diffs []string
	if !eqAny(want.HandlerShape, got.HandlerShape) {
		diffs = append(diffs, fmt.Sprintf("%s.handlershape: oracle %#v, got %#v", prefix, want.HandlerShape, got.HandlerShape))
	}
	if len(want.Nested) == len(got.Nested) {
		for i := range want.Nested {
			diffs = append(diffs, diffHandlerShapeOracle(fmt.Sprintf("%s/%s", prefix, want.Nested[i].Name), want.Nested[i], got.Nested[i])...)
		}
	}
	return diffs
}

func TestInlinedComprehensionOracle(t *testing.T) {
	cases := map[string]string{
		"module-shadow":    "x = 1\nr = [x for x in x]\n",
		"function-shadow":  "def f():\n    x = 1\n    return [x for x in x]\n",
		"lambda-capture":   "def f():\n    return [(lambda: x) for x in xs]\n",
		"class-body":       "class C:\n    r = [x for x in xs]\n",
		"nested-async-use": "async def f():\n    return [[y async for y in x] async for x in xs]\n",
		"async-one":        "async def f():\n    return [x async for x in xs]\n",
		"walrus-outer":     "def f():\n    r = [(y := x) for x in xs]\n    return y\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			or, mod := oracleOne(t, src, "exec")
			if or.Error != nil {
				t.Fatalf("CPython rejects: %+v", or.Error)
			}
			co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
			if ex != nil {
				t.Fatalf("compile error: %s: %s", ex.Type, ex.Msg)
			}
			if err := bytecode.Validate(co); err != nil {
				t.Fatal(err)
			}
			got := orochiOracleCode(co)
			diffs := diffOracle("<module>", or.Codes[0], got)
			diffs = append(diffs, diffHandlerShapeOracle("<module>", or.Codes[0], got)...)
			for _, d := range diffs {
				t.Log(d)
			}
			if len(diffs) != 0 {
				t.Errorf("%d oracle differences", len(diffs))
			}
		})
	}
}

func TestTypeParametersOracle(t *testing.T) {
	cases := map[string]string{
		"alias":          "type X = int\n",
		"generic-alias":  "type X[T] = list[T]\n",
		"generic-class":  "class C[T]:\n    pass\n",
		"generic-func":   "def f[T](x: T) -> T:\n    return x\n",
		"func-defaults":  "def f[T](x=T) -> T:\n    return x\n",
		"generic-method": "class C[T]:\n    def f(self, x: T) -> T:\n        pass\n",
		"bound-default":  "type X[T: int = bool] = T\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			or, mod := oracleOne(t, src, "exec")
			if or.Error != nil {
				t.Fatalf("CPython rejects: %+v", or.Error)
			}
			co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
			if ex != nil {
				t.Fatalf("compile error: %s: %s", ex.Type, ex.Msg)
			}
			if err := bytecode.Validate(co); err != nil {
				t.Fatal(err)
			}
			diffs := diffOracle("<module>", or.Codes[0], orochiOracleCode(co))
			for _, d := range diffs {
				t.Log(d)
			}
			if len(diffs) != 0 {
				t.Errorf("%d oracle differences", len(diffs))
			}
		})
	}
}

var _ = bufio.NewReader
