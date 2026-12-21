package aot

// This file is the Go generator of Hybrid AOT: it translates the typed form
// of the accepted functions of a program's modules (typed.go) to Go that
// runs on package aotrt, in the shape of the hand-written kernels of
// internal/vm/aot_test.go.
//
// The Go of a function is one body function with a typed Go variable for
// each local and for each temporary register and kind, and one instruction
// after the other, with a label where a jump lands. Its frame is the
// interpreter's: the body pushes it (aotrt.Push), keeps the registers in
// its variables, and writes them to the frame only where the interpreter
// could read them: at a stop, before a call of compiled code, and, when the
// frame has a frame object, at the return. A stop writes the state before
// an instruction (the bound locals whose variables may differ from the
// frame, and the instruction's live temporaries) and continues the frame in
// the interpreter at that instruction; the stops of one state share one
// block at the end of the function, which the tests of the conditions jump
// to. An entry function unpacks the arguments for the runtime (Func.Entry);
// a call of compiled code calls the callee's body.

import (
	"bytes"
	"fmt"
	"go/format"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// GenModule is one module of a program for Generate.
type GenModule struct {
	// Name is the module's name as the program imports it, "__main__" for
	// the script the program runs.
	Name string
	// Path is the path of the module's file in the program (AOTFunc.Path):
	// relative to the program's root, with '/' separators.
	Path string
	// Report is the picker's report of the module.
	Report *Report
	// Hashes are vm.AOTCodeHash of the code objects of the module's
	// accepted functions, which the caller computes with orochi's
	// compiler (package aot does not import the VM).
	Hashes map[FuncKey][32]byte
}

// FuncKey is the key of a function's code object in a module: its
// co_qualname and co_firstlineno.
type FuncKey struct {
	QualName    string
	FirstLineNo int
}

// GenModules returns the input of Generate for the program prog: one
// GenModule for each of prog.Modules, in their order, whose Name is the
// module's first name (__main__ for the entry), whose Path is the module's
// path in the program and whose Report is the picker's. A file reached
// under two import names (the entry imported under its own name) is one
// ProgramModule, and so one GenModule: the runtime binds the code objects
// of each module object made from the file to the same compiled functions,
// which read the globals of the frame's function. hashes returns the
// hashes of the code objects of a module's functions (vm.AOTCodeHash by
// co_qualname and co_firstlineno), which the caller computes with orochi's
// compiler from the module's source (vm.AOTModuleHashes): package aot does
// not import the VM. The error is hashes', or that of a program that is
// not one PickProgram made (a module with no name, path or report, or two
// modules of one path).
func GenModules(prog *Program, hashes func(m *ProgramModule) (map[FuncKey][32]byte, error)) ([]GenModule, error) {
	if prog == nil || hashes == nil {
		return nil, fmt.Errorf("aot: GenModules needs a program and its hashes")
	}
	mods := make([]GenModule, 0, len(prog.Modules))
	paths := make(map[string]bool, len(prog.Modules))
	for _, m := range prog.Modules {
		if m == nil || len(m.Names) == 0 || m.Names[0] == "" || m.Path == "" || m.Report == nil {
			return nil, fmt.Errorf("aot: a module of the program has no name, path or report")
		}
		if paths[m.Path] {
			return nil, fmt.Errorf("aot: the file %s is two modules of the program", m.Path)
		}
		paths[m.Path] = true
		h, err := hashes(m)
		if err != nil {
			return nil, err
		}
		mods = append(mods, GenModule{Name: m.Names[0], Path: m.Path, Report: m.Report, Hashes: h})
	}
	return mods, nil
}

// GenOptions are the options of Generate.
type GenOptions struct {
	// Package is the name of the Go package of the generated file.
	Package string
	// Counters makes the generated code count, per function, how often it
	// ran, stopped and unwound after a callee's error: the arrays
	// aotCounts and aotCountNames, which aotCounting turns on and off. For
	// tests.
	Counters bool
}

// Generate returns the Go source of the accepted functions of the modules
// of one program: one file of package opts.Package, gofmt'ed, whose init
// registers each function (aotrt.Register) with its module's path and its
// code object's key and hash. The output depends only on the arguments.
// The Go identifiers of a function are derived from its module's name and
// its qualname, distinct for every two functions of the program.
func Generate(mods []GenModule, opts GenOptions) ([]byte, error) {
	if !isGoIdent(opts.Package) {
		return nil, fmt.Errorf("aot: %q is not a Go package name", opts.Package)
	}
	g := &generator{opts: opts, byFunc: make(map[*Function]*genFunc)}
	names, paths := make(map[string]bool), make(map[string]bool)
	for mi := range mods {
		m := &mods[mi]
		if m.Name == "" || m.Path == "" || m.Report == nil {
			return nil, fmt.Errorf("aot: module %d has no name, path or report", mi)
		}
		if names[m.Name] {
			return nil, fmt.Errorf("aot: module %s is given twice", m.Name)
		}
		names[m.Name] = true
		if paths[m.Path] {
			// One file is one module of the program (GenModules), whose
			// functions are registered once.
			return nil, fmt.Errorf("aot: the path %s is given twice", m.Path)
		}
		paths[m.Path] = true
		quals := make(map[string]int)
		for _, fn := range m.Report.Accepted() {
			quals[fn.QualName]++
		}
		for _, fn := range m.Report.Accepted() {
			hash, ok := m.Hashes[FuncKey{fn.QualName, fn.FirstLineNo}]
			if !ok {
				return nil, fmt.Errorf("aot: no hash of %s.%s (line %d)", m.Name, fn.QualName, fn.FirstLineNo)
			}
			id := identStem(m.Name) + "_S" + identStem(fn.QualName)
			if quals[fn.QualName] > 1 {
				// Two defs of the name: the key of the code object has
				// the line.
				id += "_L" + strconv.Itoa(fn.FirstLineNo)
			}
			gf := &genFunc{mod: m, fn: fn, id: id, index: len(g.funcs), hash: hash}
			g.funcs = append(g.funcs, gf)
			g.byFunc[fn] = gf
		}
	}
	ids := make(map[string]*genFunc)
	for _, gf := range g.funcs {
		if other := ids[gf.id]; other != nil {
			return nil, fmt.Errorf("aot: %s.%s and %s.%s have one Go name", other.mod.Name, other.fn.QualName, gf.mod.Name, gf.fn.QualName)
		}
		ids[gf.id] = gf
	}
	var bodies bytes.Buffer
	for _, gf := range g.funcs {
		fg := newFuncGen(g, gf)
		if err := fg.generate(); err != nil {
			return nil, fmt.Errorf("aot: %s.%s: %v", gf.mod.Name, gf.fn.QualName, err)
		}
		bodies.Write(fg.out.Bytes())
		for site := range fg.sites {
			gf.sites = append(gf.sites, site)
		}
		sort.Slice(gf.sites, func(i, j int) bool {
			a, b := gf.sites[i], gf.sites[j]
			return a[0] < b[0] || a[0] == b[0] && a[1] < b[1]
		})
	}
	src := g.file(bodies.Bytes(), mods)
	out, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("aot: the generated code does not parse: %v\n%s", err, numbered(src))
	}
	return out, nil
}

// numbered returns src with line numbers, for the error of code that does
// not parse.
func numbered(src []byte) string {
	var b strings.Builder
	for i, line := range strings.Split(string(src), "\n") {
		fmt.Fprintf(&b, "%5d %s\n", i+1, line)
	}
	return b.String()
}

// generator is the state of Generate.
type generator struct {
	opts    GenOptions
	funcs   []*genFunc
	byFunc  map[*Function]*genFunc
	useMath bool
}

// genFunc is a function of the program.
type genFunc struct {
	mod   *GenModule
	fn    *Function
	id    string
	index int
	hash  [32]byte
	sites [][2]int // the stops of the generated code: instruction and kind, sorted
}

func (gf *genFunc) funcVar() string { return "aotFunc_" + gf.id }
func (gf *genFunc) entry() string   { return "aotEntry_" + gf.id }
func (gf *genFunc) body() string    { return "aotBody_" + gf.id }

// identStem returns the part of a Go identifier for the Python name s:
// letters and digits as they are, '_' as "__", '.' as "_0" and any other
// character as "_u", its code point in hexadecimal and "_". Distinct
// names give distinct stems, and no stem has "_S", which joins the stems
// of a module and a function.
func identStem(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_':
			b.WriteString("__")
		case r == '.':
			b.WriteString("_0")
		default:
			fmt.Fprintf(&b, "_u%x_", r)
		}
	}
	return b.String()
}

// isGoIdent reports whether s is an ASCII Go identifier.
func isGoIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// file assembles the generated file.
func (g *generator) file(bodies []byte, mods []GenModule) []byte {
	var b bytes.Buffer
	paths := make([]string, len(mods))
	for i := range mods {
		paths[i] = mods[i].Path
	}
	fmt.Fprintf(&b, "// Code generated by orochi-compile (internal/aot.Generate) from %s. DO NOT EDIT.\n\n", strings.Join(paths, ", "))
	fmt.Fprintf(&b, "package %s\n\n", g.opts.Package)
	if len(g.funcs) > 0 || g.opts.Counters {
		b.WriteString("import (\n")
		if g.useMath {
			b.WriteString("\t\"math\"\n")
		}
		if g.opts.Counters {
			b.WriteString("\t\"sync/atomic\"\n")
		}
		b.WriteString("\n\t\"github.com/i2y/orochi/aotrt\"\n)\n\n")
	}
	if len(g.funcs) > 0 {
		b.WriteString("// The compiled functions, which init registers.\nvar (\n")
		for _, gf := range g.funcs {
			fmt.Fprintf(&b, "\t%s aotrt.Func // %s.%s\n", gf.funcVar(), gf.mod.Name, gf.fn.QualName)
		}
		b.WriteString(")\n\n")
	}
	b.WriteString("func init() {\n")
	for _, gf := range g.funcs {
		fn := gf.fn
		args := make([]string, len(fn.Params))
		for i, p := range fn.Params {
			args[i] = argRep(p.Kind)
		}
		hash := make([]string, len(gf.hash))
		for i, c := range gf.hash {
			hash[i] = fmt.Sprintf("0x%02x", c)
		}
		fmt.Fprintf(&b, "\t%s = aotrt.Func{\n", gf.funcVar())
		fmt.Fprintf(&b, "\t\tPath: %s,\n", strconv.Quote(gf.mod.Path))
		fmt.Fprintf(&b, "\t\tQualname: %s,\n", strconv.Quote(fn.QualName))
		fmt.Fprintf(&b, "\t\tFirstlineno: %d,\n", fn.FirstLineNo)
		fmt.Fprintf(&b, "\t\tHash: [32]byte{%s},\n", strings.Join(hash, ", "))
		fmt.Fprintf(&b, "\t\tArgs: []aotrt.Arg{%s},\n", strings.Join(args, ", "))
		fmt.Fprintf(&b, "\t\tEntry: %s,\n\t}\n", gf.entry())
		fmt.Fprintf(&b, "\taotrt.Register(&%s)\n", gf.funcVar())
	}
	b.WriteString("}\n\n")
	if g.opts.Counters {
		n := len(g.funcs)
		b.WriteString("// aotCounting turns the counts on and off.\nvar aotCounting = true\n\n")
		fmt.Fprintf(&b, "// aotCounts are the counts of the runs, stops and unwinds of the compiled\n// code of each function, which aotCountNames names.\nvar aotCounts [%d][3]atomic.Int64\n\n", n)
		names := make([]string, n)
		sizes := make([]string, n)
		for i, gf := range g.funcs {
			names[i] = strconv.Quote(gf.mod.Name + "." + gf.fn.QualName)
			sizes[i] = fmt.Sprintf("make([]atomic.Int64, %d)", len(gf.fn.Code.Instrs))
		}
		fmt.Fprintf(&b, "// aotCountNames are module.qualname of the functions.\nvar aotCountNames = [%d]string{%s}\n\n", n, strings.Join(names, ", "))
		fmt.Fprintf(&b, "// aotStopsAt and aotAftersAt are the counts of the stops of each function\n// by instruction: before it, and after it (a call, which wrote its result,\n// or the pending work of a check of the eval breaker); aotPendingAt are the\n// counts of the pending work that the compiled code did, by instruction.\nvar (\naotStopsAt = [%d][]atomic.Int64{%s}\naotAftersAt = [%d][]atomic.Int64{%s}\naotPendingAt = [%d][]atomic.Int64{%s}\n)\n\n",
			n, strings.Join(sizes, ", "), n, strings.Join(sizes, ", "), n, strings.Join(sizes, ", "))
		fmt.Fprintf(&b, "// aotKinds are the counts of the stops of each function by kind (an\n// internal/aot.StopKind; 0 for the stops that have none).\nvar aotKinds [%d][%d]atomic.Int64\n\n", n, numStopKinds)
		sites := make([]string, n)
		for i, gf := range g.funcs {
			parts := make([]string, len(gf.sites))
			for j, site := range gf.sites {
				parts[j] = fmt.Sprintf("{%d, %d}", site[0], site[1])
			}
			sites[i] = "{" + strings.Join(parts, ", ") + "}"
		}
		list := ""
		if n > 0 {
			list = "\n" + strings.Join(sites, ",\n") + ",\n"
		}
		fmt.Fprintf(&b, "// aotStopSites are the stops that the code of each function tests: the\n// instruction and the kind, sorted.\nvar aotStopSites = [%d][][2]int{%s}\n\n", n, list)
		b.WriteString(`func aotCountEnter(i int) {
	if aotCounting {
		aotCounts[i][0].Add(1)
	}
}

func aotCountStop(i int, ts *aotrt.Thread, f *aotrt.Frame, pc int) aotrt.Value {
	if aotCounting {
		aotCounts[i][1].Add(1)
		aotStopsAt[i][pc].Add(1)
	}
	return aotrt.Continue(ts, f, pc)
}

func aotCountKind(i, kind int) {
	if aotCounting {
		aotKinds[i][kind].Add(1)
	}
}

func aotCountAfter(i int, ts *aotrt.Thread, f *aotrt.Frame, pc, at int) aotrt.Value {
	if aotCounting {
		aotCounts[i][1].Add(1)
		aotAftersAt[i][pc].Add(1)
	}
	return aotrt.Continue(ts, f, at)
}

func aotCountPending(i, pc int) {
	if aotCounting {
		aotPendingAt[i][pc].Add(1)
	}
}

func aotCountUnwind(i int, ts *aotrt.Thread, f *aotrt.Frame, pc int) aotrt.Value {
	if aotCounting {
		aotCounts[i][2].Add(1)
	}
	return aotrt.ContinueError(ts, f, pc)
}

`)
	}
	b.Write(bodies)
	return b.Bytes()
}

// argRep is the aotrt.Arg of a parameter of kind k.
func argRep(k Kind) string {
	switch k {
	case KindFloat:
		return "aotrt.ArgFloat"
	case KindBool:
		return "aotrt.ArgBool"
	case KindList:
		return "aotrt.ArgList"
	case KindTuple:
		return "aotrt.ArgTuple"
	}
	return "aotrt.ArgInt"
}

// funcGen generates the Go of one function.
type funcGen struct {
	g    *generator
	gf   *genFunc
	fn   *Function
	co   *bytecode.Code
	nloc int
	nreg int

	out  bytes.Buffer // the function's code
	body bytes.Buffer // the instructions of the body

	succs  [][]int
	reach  []bool
	dirty  [][]bool // per instruction: the locals whose variables may differ from the frame
	labels map[int]bool
	flags  []bool // per local: it has a bound flag

	vars     map[string]string // declared variables: their Go types
	read     map[string]bool   // variables the code reads
	params   map[string]bool
	stops    map[int]bool    // the states whose stop blocks are used
	sites    map[[2]int]bool // the stops by instruction and kind
	tail     bytes.Buffer    // the blocks after the code: stops, after-call and pending
	maxState int
}

func newFuncGen(g *generator, gf *genFunc) *funcGen {
	co := gf.fn.Code
	nloc := len(co.LocalsPlusNames)
	return &funcGen{
		g: g, gf: gf, fn: gf.fn, co: co,
		nloc:   nloc,
		nreg:   nloc + co.NRegs,
		labels: make(map[int]bool),
		vars:   make(map[string]string),
		read:   make(map[string]bool),
		params: make(map[string]bool),
		stops:  make(map[int]bool),
		sites:  make(map[[2]int]bool),
	}
}

// line writes a line of the body.
func (fg *funcGen) line(format string, args ...any) {
	fmt.Fprintf(&fg.body, format, args...)
	fg.body.WriteByte('\n')
}

// declare records the variable name of Go type typ.
func (fg *funcGen) declare(name, typ string) string {
	if fg.params[name] {
		return name
	}
	if t, ok := fg.vars[name]; ok && t != typ {
		panic(fmt.Sprintf("aot: variable %s of types %s and %s", name, t, typ))
	}
	fg.vars[name] = typ
	return name
}

// use returns the name of the variable, which the code reads.
func (fg *funcGen) use(name, typ string) string {
	fg.declare(name, typ)
	fg.read[name] = true
	return name
}

// scratch returns the scratch variable of Go type typ, read.
func (fg *funcGen) scratch(name string) string {
	typ := map[string]string{"ok": "bool", "v": "aotrt.Value", "r": "aotrt.Value", "callee": "*aotrt.Function",
		"xi": "int64", "xf": "float64", "xb": "bool", "xl": "aotrt.Value"}[name]
	return fg.use(name, typ)
}

// goType is the Go type of a value of kind k.
func goType(k Kind) string {
	switch k {
	case KindInt:
		return "int64"
	case KindFloat:
		return "float64"
	case KindBool:
		return "bool"
	}
	return "aotrt.Value"
}

// localName is the variable of local r: l<r>, and the local's name when it
// is an ASCII identifier.
func (fg *funcGen) localName(r int) string {
	name := "l" + strconv.Itoa(r)
	if py := fg.co.LocalsPlusNames[r]; isGoIdent(py) {
		name += "_" + py
	}
	return name
}

// flagName is the bound flag of local r.
func (fg *funcGen) flagName(r int) string { return fg.localName(r) + "ok" }

// tempName is the variable of temporary r holding a value of kind k, with
// the suffix part for the kinds of several variables (a range: lo, hi and
// st; a range iterator: nx, sp and ln; a list or tuple iterator: sq, the
// sequence, and ix, the index of its next item or -1).
func tempName(r int, k Kind, part string) string {
	base := "t" + strconv.Itoa(r)
	switch k {
	case KindInt:
		return base + "i"
	case KindFloat:
		return base + "f"
	case KindBool:
		return base + "b"
	case KindRange, KindRangeIter, KindListIter, KindTupleIter:
		return base + part
	}
	return base + "v"
}

// iterVars returns the variables of the list or tuple iterator in register
// r (a temporary), read: the sequence and the index.
func (fg *funcGen) iterVars(r int, k Kind) (seq, index string) {
	return fg.use(tempName(r, k, "sq"), "aotrt.Value"), fg.use(tempName(r, k, "ix"), "int64")
}

// seqName is the part of the names of the functions of aotrt for a list or
// a tuple (or its iterator): List or Tuple.
func seqName(k Kind) string {
	if k == KindTuple || k == KindTupleIter {
		return "Tuple"
	}
	return "List"
}

// box returns the Go expression of the Value of register r before pc, as
// the interpreter holds it in a register: an int or a float inline, True or
// False, None, the list or tuple object.
func (fg *funcGen) box(pc, r int) string {
	switch k := fg.kind(pc, r); k {
	case KindInt:
		return "aotrt.Int(" + fg.data(pc, r) + ")"
	case KindFloat:
		return "aotrt.Float(" + fg.data(pc, r) + ")"
	case KindBool:
		return "aotrt.Bool(" + fg.data(pc, r) + ")"
	case KindNone:
		return "aotrt.None()"
	case KindList, KindTuple:
		return fg.data(pc, r)
	default:
		panic(fmt.Sprintf("aot: a box of r%d, %s, at %d", r, k, pc))
	}
}

// asItem writes the test of the item v (an aotrt.Value) of a sequence whose
// items are of kind elem, StopItemType before pc, into the scratch
// variable x, of elem's Go type, which it returns.
func (fg *funcGen) asItem(pc int, elem Kind, v, x string) string {
	as := map[Kind]string{KindInt: "AsInt", KindFloat: "AsFloat", KindBool: "AsBool"}[elem]
	if as == "" {
		panic(fmt.Sprintf("aot: an item of kind %s at %d", elem, pc))
	}
	fg.line("%s, %s = aotrt.%s(%s)", fg.use(x, goType(elem)), fg.scratch("ok"), as, v)
	fg.stopIf(StopItemType, "!ok", pc)
	return x
}

// itemScratch is the scratch variable of an item of kind elem: xi, xf or
// xb.
func itemScratch(elem Kind) string {
	return map[Kind]string{KindInt: "xi", KindFloat: "xf", KindBool: "xb"}[elem]
}

// regVar returns the variable of the value of register r, whose kind is k
// (a data kind, an object kind), read.
func (fg *funcGen) regVar(r int, k Kind) string {
	return fg.use(fg.regName(r, k), goType(k))
}

// slot returns the slot of register r before instruction pc.
func (fg *funcGen) slot(pc, r int) Slot { return fg.fn.Instrs[pc].In[r] }

// kind returns the kind of register r before instruction pc.
func (fg *funcGen) kind(pc, r int) Kind { return fg.slot(pc, r).Type.Kind }

// data returns the Go expression of the data value of register r before
// pc (int, float or bool).
func (fg *funcGen) data(pc, r int) string { return fg.regVar(r, fg.kind(pc, r)) }

// intOf returns the int64 expression of register r (an int or a bool).
func (fg *funcGen) intOf(pc, r int) string {
	switch fg.kind(pc, r) {
	case KindBool:
		return "aotrt.BoolInt(" + fg.data(pc, r) + ")"
	case KindInt:
		return fg.data(pc, r)
	}
	panic(fmt.Sprintf("aot: r%d is %s, not an int, at %d", r, fg.kind(pc, r), pc))
}

// floatOf returns the float64 expression of register r (an int, a bool or
// a float), its double as PyFloat_AsDouble and convertToDouble convert it:
// Go converts an int64 rounding to nearest, half to even, as
// PyLong_AsDouble does.
func (fg *funcGen) floatOf(pc, r int) string {
	switch fg.kind(pc, r) {
	case KindBool:
		return "aotrt.BoolFloat(" + fg.data(pc, r) + ")"
	case KindInt:
		return "float64(" + fg.data(pc, r) + ")"
	case KindFloat:
		return fg.data(pc, r)
	}
	panic(fmt.Sprintf("aot: r%d is %s, not a number, at %d", r, fg.kind(pc, r), pc))
}

// truth returns the Go expression of the truth of register r (int, float,
// bool; None is handled by the callers): PyObject_IsTrue's.
func (fg *funcGen) truth(pc, r int) string {
	switch fg.kind(pc, r) {
	case KindInt, KindFloat:
		return fg.data(pc, r) + " != 0"
	case KindBool:
		return fg.data(pc, r)
	}
	panic(fmt.Sprintf("aot: the truth of r%d, %s, at %d", r, fg.kind(pc, r), pc))
}

// isZero returns the Go condition that register r, a divisor, is zero.
func (fg *funcGen) isZero(pc, r int) string {
	if fg.kind(pc, r) == KindBool {
		return "!" + fg.data(pc, r)
	}
	return fg.data(pc, r) + " == 0"
}

// assign writes expr, of kind k, to register r: its variable, and the
// bound flag of a local. A None, a NULL and the result of a call that
// never returns have no variable.
func (fg *funcGen) assign(r int, k Kind, expr string) {
	switch k {
	case KindInt, KindFloat, KindBool, KindFunc, KindMathModule, KindModule, KindMathFunc, KindBuiltin, KindList, KindTuple:
		if name := fg.regName(r, k); expr != name {
			fg.line("%s = %s", fg.declare(name, goType(k)), expr)
		}
	case KindNone, KindNull, KindNever:
	default:
		panic(fmt.Sprintf("aot: an assignment of %s to r%d", k, r))
	}
	if r < fg.nloc && fg.flags[r] {
		fg.line("%s = true", fg.declare(fg.flagName(r), "bool"))
	}
}

// regName is the variable of register r of kind k (not a range or an
// iterator, which have several).
func (fg *funcGen) regName(r int, k Kind) string {
	if r < fg.nloc {
		return fg.localName(r)
	}
	return tempName(r, k, "")
}

// setReg writes the code that writes register r, of type t, from its
// variables to the frame.
func (fg *funcGen) setReg(w *bytes.Buffer, r int, t Type) {
	switch t.Kind {
	case KindInt:
		fmt.Fprintf(w, "aotrt.SetInt(f, %d, %s)\n", r, fg.regVar(r, KindInt))
	case KindFloat:
		fmt.Fprintf(w, "aotrt.SetFloat(f, %d, %s)\n", r, fg.regVar(r, KindFloat))
	case KindBool:
		fmt.Fprintf(w, "aotrt.SetBool(f, %d, %s)\n", r, fg.regVar(r, KindBool))
	case KindNone:
		fmt.Fprintf(w, "aotrt.SetNone(f, %d)\n", r)
	case KindNull:
		fmt.Fprintf(w, "aotrt.SetNull(f, %d)\n", r)
	case KindFunc, KindMathModule, KindModule, KindMathFunc, KindBuiltin, KindList, KindTuple:
		fmt.Fprintf(w, "aotrt.SetValue(f, %d, %s)\n", r, fg.regVar(r, t.Kind))
	case KindListIter, KindTupleIter:
		seq, index := fg.iterVars(r, t.Kind)
		fmt.Fprintf(w, "aotrt.Set%sIter(f, %d, %s, %s)\n", seqName(t.Kind), r, seq, index)
	case KindRange:
		fmt.Fprintf(w, "aotrt.SetRange(ts, f, %d, %s, %s, %s)\n", r,
			fg.use(tempName(r, KindRange, "lo"), "int64"), fg.use(tempName(r, KindRange, "hi"), "int64"), fg.use(tempName(r, KindRange, "st"), "int64"))
	case KindRangeIter:
		fmt.Fprintf(w, "aotrt.SetRangeIter(f, %d, %s, %s, %s)\n", r,
			fg.use(tempName(r, KindRangeIter, "nx"), "int64"), fg.use(tempName(r, KindRangeIter, "sp"), "int64"), fg.use(tempName(r, KindRangeIter, "ln"), "int64"))
	default:
		panic(fmt.Sprintf("aot: write back r%d of %s", r, t))
	}
}

// writeLocals writes the code that writes the locals of dirty that are
// bound before instruction q.
func (fg *funcGen) writeLocals(w *bytes.Buffer, q int, dirty []bool) {
	for r := 0; r < fg.nloc; r++ {
		t := fg.fn.Locals[r]
		if !dirty[r] || t.Kind == KindNever {
			continue
		}
		switch fg.slot(q, r).Binding {
		case Set:
			fg.setReg(w, r, t)
		case MaybeSet:
			fmt.Fprintf(w, "if %s {\n", fg.use(fg.flagName(r), "bool"))
			fg.setReg(w, r, t)
			w.WriteString("}\n")
		}
	}
}

// writeState writes the code that writes the state before instruction q to
// the frame: the locals that may differ from the frame and the live
// temporaries.
func (fg *funcGen) writeState(w *bytes.Buffer, q int) {
	fg.writeLocals(w, q, fg.dirty[q])
	for _, r := range fg.fn.Instrs[q].Live {
		fg.setReg(w, int(r), fg.slot(q, int(r)).Type)
	}
}

// cont is the call that continues the frame in the interpreter at pc.
func (fg *funcGen) cont(pc int) string {
	if fg.g.opts.Counters {
		return fmt.Sprintf("aotCountStop(%d, ts, f, %d)", fg.gf.index, pc)
	}
	return fmt.Sprintf("aotrt.Continue(ts, f, %d)", pc)
}

// after is the call that continues the frame in the interpreter after the
// call at pc, which wrote its result.
func (fg *funcGen) after(pc int) string { return fg.afterAt(pc, pc+1) }

// afterAt is the call that continues the frame in the interpreter at the
// instruction at, after the work of the instruction pc: a call, which wrote
// its result, or the pending work of a check of the eval breaker.
func (fg *funcGen) afterAt(pc, at int) string {
	if fg.g.opts.Counters {
		return fmt.Sprintf("aotCountAfter(%d, ts, f, %d, %d)", fg.gf.index, pc, at)
	}
	return fmt.Sprintf("aotrt.Continue(ts, f, %d)", at)
}

// unwind is the call that unwinds the frame from the call at pc.
func (fg *funcGen) unwind(pc int) string {
	if fg.g.opts.Counters {
		return fmt.Sprintf("aotCountUnwind(%d, ts, f, %d)", fg.gf.index, pc)
	}
	return fmt.Sprintf("aotrt.ContinueError(ts, f, %d)", pc)
}

// numStopKinds is the length of the counters' arrays of the kinds.
const numStopKinds = NumStopKinds

// gotoStop returns the jump of a stop of kind at instruction pc to label
// (s<pc>, the stop before pc, c<pc>, the stop after the call at pc, or
// w<pc>, the stop after the pending work of the check at pc).
// With counters, the jump first counts the stop under its kind. The site
// is recorded for aotStopSites.
func (fg *funcGen) gotoStop(kind StopKind, pc int, label string) string {
	return fg.countKind(kind, pc) + "goto " + label
}

// countKind returns the code that counts a stop of kind at instruction pc
// (nothing without counters), and records the site.
func (fg *funcGen) countKind(kind StopKind, pc int) string {
	fg.sites[[2]int{pc, int(kind)}] = true
	if fg.g.opts.Counters {
		return fmt.Sprintf("aotCountKind(%d, %d) // %s\n", fg.gf.index, kind, kind)
	}
	return ""
}

// stopIf writes the test of a stop of kind before instruction q: when cond
// holds, the code jumps to the stop block of q.
func (fg *funcGen) stopIf(kind StopKind, cond string, q int) {
	fg.stops[q] = true
	fg.line("if %s {\n%s\n}", cond, fg.gotoStop(kind, q, fmt.Sprintf("s%d", q)))
}

// stopNow writes an unconditional stop of kind before instruction q.
func (fg *funcGen) stopNow(kind StopKind, q int) {
	fg.stops[q] = true
	fg.line("%s", fg.gotoStop(kind, q, fmt.Sprintf("s%d", q)))
}

// generate generates the function.
func (fg *funcGen) generate() error {
	fn := fg.fn
	if len(fn.Instrs) != len(fg.co.Instrs) || len(fn.Locals) != fg.nloc || len(fn.Params) > fg.nloc {
		return fmt.Errorf("the typed form does not match the code")
	}
	for pc := range fn.Instrs {
		if fn.Instrs[pc].Reachable && len(fn.Instrs[pc].In) != fg.nreg {
			return fmt.Errorf("instruction %d has %d slots for %d registers", pc, len(fn.Instrs[pc].In), fg.nreg)
		}
	}
	if err := fg.analyze(); err != nil {
		return err
	}
	for i := range fn.Params {
		fg.params[fg.localName(i)] = true
	}
	// The function's entry: the check of the eval breaker of RESUME, whose
	// work the interpreter does before it steps over the NOP that stands
	// for RESUME (skipInitialNop). A function whose body is on the line of
	// the def has no NOP: its frame goes on with the first instruction.
	first := 0
	if fg.co.Instrs[0].Op == bytecode.OpNop {
		first = 1
	}
	fg.line("if aotrt.Breaker(ts) {\ngoto p0\n}\nq0:")
	fg.tail.WriteString("p0:\n")
	fg.pendingWork(0, 0, first, "q0")
	for pc := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		if fg.labels[pc] {
			fg.line("L%d:", pc)
		}
		if err := fg.instr(pc); err != nil {
			return fmt.Errorf("instruction %d (%s): %v", pc, fg.co.Instrs[pc].Op, err)
		}
	}
	// The stop blocks.
	states := make([]int, 0, len(fg.stops))
	for q := range fg.stops {
		states = append(states, q)
	}
	sort.Ints(states)
	for _, q := range states {
		fmt.Fprintf(&fg.tail, "s%d:\n", q)
		fg.writeState(&fg.tail, q)
		fmt.Fprintf(&fg.tail, "return %s\n", fg.cont(q))
	}
	fg.assemble()
	return nil
}

// analyze computes the control flow of the generated code (the typed
// form's, without the jumps that the static types decide), the
// reachability, the labels, the bound flags and the dirty locals.
func (fg *funcGen) analyze() error {
	fn, co := fg.fn, fg.co
	n := len(co.Instrs)
	fg.succs = make([][]int, n)
	fg.reach = make([]bool, n)
	work := []int{0}
	fg.reach[0] = true
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if !fn.Instrs[pc].Reachable {
			return fmt.Errorf("instruction %d is reached but the typed form has it unreachable", pc)
		}
		ss := fg.successors(pc)
		for _, s := range ss {
			if s < 0 || s >= n {
				return fmt.Errorf("instruction %d goes to %d, outside the code", pc, s)
			}
			if !fg.reach[s] {
				fg.reach[s] = true
				work = append(work, s)
			}
		}
		fg.succs[pc] = ss
	}
	// Labels: the targets of the jumps that the code makes.
	for pc := 0; pc < n; pc++ {
		if !fg.reach[pc] {
			continue
		}
		for _, s := range fg.succs[pc] {
			if s != pc+1 || fg.isJump(pc) {
				fg.labels[s] = true
			}
		}
		if op := co.Instrs[pc].Op; op == bytecode.OpForIter && int(co.Instrs[pc].C) == pc+1 {
			return fmt.Errorf("instruction %d: a ForIter whose loop ends at the next instruction", pc)
		}
	}
	// Bound flags: a local that is maybe set where the code is.
	fg.flags = make([]bool, fg.nloc)
	for pc := 0; pc < n; pc++ {
		if !fg.reach[pc] {
			continue
		}
		for r := len(fn.Params); r < fg.nloc; r++ {
			if fn.Instrs[pc].In[r].Binding == MaybeSet {
				fg.flags[r] = true
			}
		}
	}
	// Dirty locals: forward, may.
	fg.dirty = make([][]bool, n)
	entry := make([]bool, fg.nloc)
	for i := range fn.Params {
		entry[i] = true
	}
	fg.dirty[0] = entry
	work = []int{0}
	queued := make([]bool, n)
	queued[0] = true
	for len(work) > 0 {
		pc := work[0]
		work = work[1:]
		queued[pc] = false
		for _, s := range fg.succs[pc] {
			out := fg.dirtyOut(pc, s)
			changed := false
			if fg.dirty[s] == nil {
				fg.dirty[s] = out
				changed = true
			} else {
				for r, d := range out {
					if d && !fg.dirty[s][r] {
						fg.dirty[s][r] = true
						changed = true
					}
				}
			}
			if changed && !queued[s] {
				queued[s] = true
				work = append(work, s)
			}
		}
	}
	return nil
}

// isJump reports whether the code of instruction pc ends with a jump to
// its successors (pc+1 included, as a JumpIf* whose condition is static).
func (fg *funcGen) isJump(pc int) bool {
	switch fg.co.Instrs[pc].Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return true
	}
	return false
}

// successors returns the instructions that instruction pc goes to in the
// generated code.
func (fg *funcGen) successors(pc int) []int {
	ins := fg.co.Instrs[pc]
	ti := &fg.fn.Instrs[pc]
	switch ins.Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return []int{int(ins.A)}
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		if ti.In[ins.A].Type.Kind == KindNone {
			// None is false.
			if ins.Op == bytecode.OpJumpIfFalse {
				return []int{int(ins.B)}
			}
			return []int{pc + 1}
		}
		return []int{pc + 1, int(ins.B)}
	case bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		isNone := ti.In[ins.A].Type.Kind == KindNone
		if isNone == (ins.Op == bytecode.OpJumpIfNone) {
			return []int{int(ins.B)}
		}
		return []int{pc + 1}
	case bytecode.OpForIter:
		return []int{pc + 1, int(ins.C)}
	case bytecode.OpReturn:
		return nil
	case bytecode.OpCheckFast:
		if ti.In[ins.A].Binding == Unset {
			return nil
		}
	case bytecode.OpCall:
		if ti.Call == nil || ti.Call.Result.Kind == KindNever {
			return nil
		}
	}
	return []int{pc + 1}
}

// writesA reports whether the instruction writes its register A.
func writesA(op bytecode.Op) bool {
	switch op {
	case bytecode.OpNop, bytecode.OpCheckFast, bytecode.OpJump, bytecode.OpJumpBackward,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpReturn, bytecode.OpStoreItem:
		return false
	}
	return true
}

// dirtyOut returns the dirty locals after instruction pc on its way to s.
func (fg *funcGen) dirtyOut(pc, s int) []bool {
	ins := fg.co.Instrs[pc]
	out := append([]bool(nil), fg.dirty[pc]...)
	if ins.Op == bytecode.OpCall && fg.fn.Instrs[pc].Call.Kind == CallFunc {
		// The locals are written before the call, and the frame's are
		// the truth after it.
		for r := range out {
			out[r] = false
		}
	}
	if ins.Op == bytecode.OpForIter && s == int(ins.C) && s != pc+1 {
		return out
	}
	if writesA(ins.Op) && int(ins.A) < fg.nloc {
		out[ins.A] = true
	}
	if ins.Op == bytecode.OpUnpackSequence {
		// The targets A to A+C-1.
		for r := int(ins.A); r < int(ins.A)+int(ins.C) && r < fg.nloc; r++ {
			out[r] = true
		}
	}
	return out
}

// assemble writes the function: its comment, its entry and its body.
func (fg *funcGen) assemble() {
	gf, fn, co := fg.gf, fg.fn, fg.co
	w := &fg.out
	fmt.Fprintf(w, "// %s.%s (%s, line %d): %s\n//\n", gf.mod.Name, fn.QualName, gf.mod.Path, fn.FirstLineNo, fn.Signature())
	for pc, in := range co.Instrs {
		mark := ""
		if !fg.reach[pc] {
			mark = " (not compiled)"
		}
		fmt.Fprintf(w, "//\t%3d %s A=%d B=%d C=%d%s\n", pc, in.Op, in.A, in.B, in.C, mark)
	}
	w.WriteString("\n")
	// The entry.
	fmt.Fprintf(w, "func %s(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {\n", gf.entry())
	params := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		name := fmt.Sprintf("a%d", i)
		params[i] = name
		switch p.Kind {
		case KindInt:
			fmt.Fprintf(w, "%s, _ := aotrt.AsInt(args[%d])\n", name, i)
		case KindFloat:
			fmt.Fprintf(w, "%s, _ := aotrt.AsFloat(args[%d])\n", name, i)
		case KindBool:
			fmt.Fprintf(w, "%s, _ := aotrt.AsBool(args[%d])\n", name, i)
		case KindList, KindTuple:
			fmt.Fprintf(w, "%s := args[%d]\n", name, i)
		}
	}
	fmt.Fprintf(w, "return %s(%s)\n}\n\n", gf.body(), strings.Join(append([]string{"ts", "fn"}, params...), ", "))
	// The body.
	sig := []string{"ts *aotrt.Thread", "fn *aotrt.Function"}
	for i, p := range fn.Params {
		sig = append(sig, fmt.Sprintf("%s %s", fg.localName(i), goType(p.Kind)))
	}
	fmt.Fprintf(w, "func %s(%s) aotrt.Value {\n", gf.body(), strings.Join(sig, ", "))
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountEnter(%d)\n", gf.index)
	}
	w.WriteString("f := aotrt.Push(ts, fn)\n")
	names := make([]string, 0, len(fg.vars))
	for name := range fg.vars {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return varOrder(names[i]) < varOrder(names[j]) })
	if len(names) > 0 {
		w.WriteString("var (\n")
		for _, name := range names {
			fmt.Fprintf(w, "%s %s\n", name, fg.vars[name])
		}
		w.WriteString(")\n")
		for _, name := range names {
			if !fg.read[name] {
				fmt.Fprintf(w, "_ = %s\n", name)
			}
		}
	}
	w.Write(fg.body.Bytes())
	w.Write(fg.tail.Bytes())
	w.WriteString("}\n\n")
}

// varOrder is the sort key of a variable: the locals and their flags by
// register, the temporaries by register, the scratch variables last.
func varOrder(name string) string {
	switch name[0] {
	case 'l', 't':
		i := 1
		for i < len(name) && name[i] >= '0' && name[i] <= '9' {
			i++
		}
		if i > 1 {
			n, _ := strconv.Atoi(name[1:i])
			return fmt.Sprintf("%c%06d%s", name[0], n, name[i:])
		}
	}
	return "z" + name
}

// instr writes the code of instruction pc.
func (fg *funcGen) instr(pc int) error {
	ins := fg.co.Instrs[pc]
	ti := &fg.fn.Instrs[pc]
	A, B, C := int(ins.A), int(ins.B), int(ins.C)
	switch op := ins.Op; op {
	case bytecode.OpNop, bytecode.OpLoadNull:
	case bytecode.OpMove:
		fg.move(pc, A, B)
	case bytecode.OpLoadConst:
		if c := fg.co.Consts[B]; c.Kind == bytecode.ConstInt && c.Big != nil {
			// The condition keeps the code after the stop reachable for vet.
			fg.stopIf(StopIntOverflow, "true", pc)
			fg.assign(A, KindInt, "0")
			break
		}
		return fg.loadConst(A, fg.co.Consts[B])
	case bytecode.OpLoadInt:
		return fg.loadConst(A, bytecode.Const{Kind: bytecode.ConstInt, Int: int64(B)})
	case bytecode.OpLoadCommonConstant:
		c, ok := bytecode.CommonConstantValue(ins.B)
		if !ok {
			return fmt.Errorf("the common constant %d", ins.B)
		}
		return fg.loadConst(A, c)
	case bytecode.OpLoadNone:
		fg.assign(A, KindNone, "")
	case bytecode.OpCheckFast:
		switch ti.In[A].Binding {
		case MaybeSet:
			fg.stopIf(StopUnbound, "!"+fg.use(fg.flagName(A), "bool"), pc)
		case Unset:
			fg.stopNow(StopUnbound, pc)
		}
	case bytecode.OpLoadGlobal:
		// A kind that a newer picker resolves is an error, not wrong code.
		switch g := ti.Global; {
		case g == nil:
			return fmt.Errorf("a global with no resolution")
		case g.Kind != GlobalFunc && g.Kind != GlobalMath && g.Kind != GlobalModule && g.Kind != GlobalBuiltin:
			return fmt.Errorf("the global %s of kind %s", g.Name, g.Kind)
		case g.Kind == GlobalModule && (g.Module == nil || ti.Result.Kind != KindModule):
			return fmt.Errorf("the global %s of a module with no module", g.Name)
		}
		// The value is checked where it is used: a module's attribute at
		// the LoadMethod, a callable at the Call.
		fg.line("%s, %s = aotrt.LoadGlobal(ts, f, %d, %d)", fg.scratch("v"), fg.scratch("ok"), pc, B)
		fg.stopIf(StopGlobal, "!ok", pc)
		fg.assign(A, ti.Result.Kind, "v")
	case bytecode.OpLoadMethod:
		switch k := fg.kind(pc, B); k {
		case KindMathModule:
			fg.line("%s, %s = aotrt.LoadModuleAttr(ts, f, %d, %d, %s)", fg.scratch("v"), fg.scratch("ok"), pc, C, fg.regVar(B, KindMathModule))
			fg.stopIf(StopMathAttr, "!ok", pc)
			fg.assign(A, KindMathFunc, "v")
		case KindModule:
			return fg.moduleAttr(pc, A, B, C)
		default:
			return fmt.Errorf("an attribute of %s", k)
		}
	case bytecode.OpNegative, bytecode.OpIntrinsic1, bytecode.OpInvert:
		return fg.unary(pc, op, A, B, ti.Result.Kind)
	case bytecode.OpNot:
		var e string
		switch fg.kind(pc, B) {
		case KindNone:
			e = "true"
		case KindBool:
			e = "!" + fg.data(pc, B)
		default:
			e = fg.data(pc, B) + " == 0"
		}
		fg.assign(A, KindBool, e)
	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide,
		bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift,
		bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor,
		bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
		bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide, bytecode.OpInplaceRemainder,
		bytecode.OpInplacePower, bytecode.OpInplaceLshift, bytecode.OpInplaceRshift,
		bytecode.OpInplaceAnd, bytecode.OpInplaceOr, bytecode.OpInplaceXor:
		return fg.binary(pc, binaryBase(op), A, B, C, ti.Result.Kind)
	case bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpEq, bytecode.OpNe:
		return fg.compare(pc, op, A, B, C)
	case bytecode.OpIs, bytecode.OpIsNot:
		lk, rk := fg.kind(pc, B), fg.kind(pc, C)
		var e string
		switch {
		case lk == KindNone || rk == KindNone:
			e = strconv.FormatBool((lk == rk) == (op == bytecode.OpIs))
		case lk == KindBool && rk == KindBool:
			goOp := "=="
			if op == bytecode.OpIsNot {
				goOp = "!="
			}
			e = fg.data(pc, B) + " " + goOp + " " + fg.data(pc, C)
		default:
			return fmt.Errorf("an identity of %s and %s", lk, rk)
		}
		fg.assign(A, KindBool, e)
	case bytecode.OpJump:
		fg.line("goto L%d", A)
	case bytecode.OpJumpBackward:
		// The check of the eval breaker of JumpBackward, whose pending
		// work the compiled code does, then jumps. There is no step budget
		// to count the step of (StopPendingBreaker). The work goes on at
		// r<pc>, the jump, so that the loop's header has one back edge,
		// the form in which the Go compiler finds the loop's induction
		// variables (their bounds take overflow and sign tests out of the
		// loop).
		fg.line("if aotrt.Breaker(ts) {\ngoto p%d\n}\nr%d:", pc, pc)
		fg.line("goto L%d", A)
		fmt.Fprintf(&fg.tail, "p%d:\n", pc)
		fg.pendingWork(pc, pc, A, fmt.Sprintf("r%d", pc))
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		if B == pc+1 {
			// A jump to the next instruction.
			break
		}
		if fg.kind(pc, A) == KindNone {
			if op == bytecode.OpJumpIfFalse {
				fg.line("goto L%d", B)
			}
			break
		}
		cond := fg.truth(pc, A)
		if op == bytecode.OpJumpIfFalse {
			cond = "!(" + cond + ")"
		}
		fg.line("if %s {\ngoto L%d\n}", cond, B)
	case bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		if B != pc+1 && (fg.kind(pc, A) == KindNone) == (op == bytecode.OpJumpIfNone) {
			fg.line("goto L%d", B)
		}
	case bytecode.OpGetIter:
		if k := fg.kind(pc, B); k == KindList || k == KindTuple {
			// list_iter, tuple_iter: the iterator at the first item.
			it := ti.Result.Kind
			fg.line("%s, %s = %s, 0", fg.declare(tempName(A, it, "sq"), "aotrt.Value"), fg.declare(tempName(A, it, "ix"), "int64"), fg.regVar(B, k))
			break
		}
		lo, hi, st := fg.use(tempName(B, KindRange, "lo"), "int64"), fg.use(tempName(B, KindRange, "hi"), "int64"), fg.use(tempName(B, KindRange, "st"), "int64")
		fg.line("%s, %s = aotrt.RangeIterLength(%s, %s, %s)", fg.scratch("xi"), fg.scratch("ok"), lo, hi, st)
		fg.stopIf(StopLongRange, "!ok", pc)
		fg.line("%s, %s, %s = %s, %s, xi", fg.declare(tempName(A, KindRangeIter, "nx"), "int64"), fg.declare(tempName(A, KindRangeIter, "sp"), "int64"),
			fg.declare(tempName(A, KindRangeIter, "ln"), "int64"), lo, st)
	case bytecode.OpForIter:
		if k := fg.kind(pc, B); k == KindListIter || k == KindTupleIter {
			fg.forIterSeq(pc, A, B, C, k)
			break
		}
		nx, sp, ln := fg.use(tempName(B, KindRangeIter, "nx"), "int64"), fg.use(tempName(B, KindRangeIter, "sp"), "int64"), fg.use(tempName(B, KindRangeIter, "ln"), "int64")
		fg.line("if %s <= 0 {\ngoto L%d\n}", ln, C)
		fg.assign(A, KindInt, nx)
		fg.line("%s += %s", nx, sp)
		fg.line("%s--", ln)
	case bytecode.OpGetItem:
		k := fg.kind(pc, B)
		elem := fg.slot(pc, B).Type.Elem
		fg.line("%s, %s = aotrt.%sItem(%s, %s)", fg.scratch("v"), fg.scratch("ok"), seqName(k), fg.regVar(B, k), fg.data(pc, C))
		fg.stopIf(StopIndex, "!ok", pc)
		fg.assign(A, elem, fg.asItem(pc, elem, "v", itemScratch(elem)))
	case bytecode.OpStoreItem:
		fg.line("%s = aotrt.ListSetItem(%s, %s, %s)", fg.scratch("ok"), fg.regVar(A, KindList), fg.data(pc, B), fg.box(pc, C))
		fg.stopIf(StopIndex, "!ok", pc)
	case bytecode.OpUnpackSequence:
		fg.unpack(pc, A, B, C)
	case bytecode.OpBuildTuple, bytecode.OpBuildList:
		items := make([]string, C)
		for i := range items {
			items[i] = fg.box(pc, B+i)
		}
		name := "BuildTuple"
		if op == bytecode.OpBuildList {
			name = "BuildList"
		}
		fg.assign(A, ti.Result.Kind, fmt.Sprintf("aotrt.%s(%s)", name, strings.Join(items, ", ")))
	case bytecode.OpCall:
		return fg.call(pc, A, B, C)
	case bytecode.OpReturn:
		fg.ret(pc, A)
	default:
		return fmt.Errorf("no code for %s", op)
	}
	return nil
}

// forIterSeq writes the ForIter A = next(B) of a list or tuple iterator
// (of kind k) that jumps to C at its end: the interpreter's step of
// list_iterator and tuple_iterator (the list's length is read at each
// item, as the list may have changed), and the test of the item
// (StopItemType, before the step: the iterator is written back at the
// item, which the interpreter's ForIter then takes). At the end the
// iterator is exhausted (index -1), as the interpreter's step leaves it.
func (fg *funcGen) forIterSeq(pc, A, B, C int, k Kind) {
	seq, index := fg.iterVars(B, k)
	elem := fg.slot(pc, B).Type.Elem
	fg.line("%s, %s = aotrt.%sNext(%s, %s)", fg.scratch("v"), fg.scratch("ok"), seqName(k), seq, index)
	fg.line("if !ok {\n%s = -1\ngoto L%d\n}", index, C)
	x := fg.asItem(pc, elem, "v", itemScratch(elem))
	fg.line("%s++", index)
	fg.assign(A, elem, x)
}

// unpack writes the UnpackSequence A..A+C-1 = the items of B, a list or a
// tuple: the test of the length (StopUnpackLength) and of each item
// (StopItemType), all before the targets are written, since B may be one of
// them and the stop writes the state before the instruction.
func (fg *funcGen) unpack(pc, A, B, C int) {
	k := fg.kind(pc, B)
	elem := fg.slot(pc, B).Type.Elem
	seq := fg.regVar(B, k)
	fg.stopIf(StopUnpackLength, fmt.Sprintf("aotrt.%sLen(%s) != %d", seqName(k), seq, C), pc)
	xs := make([]string, C)
	for i := range xs {
		xs[i] = fg.asItem(pc, elem, fmt.Sprintf("aotrt.%sAt(%s, %d)", seqName(k), seq, i), fmt.Sprintf("u%d%s", i, itemScratch(elem)[1:]))
	}
	for i, x := range xs {
		fg.assign(A+i, elem, x)
	}
}

// moduleAttr writes the LoadMethod A = B.<name C> of a module of the
// program (StopModuleAttr): the attribute through the instruction's cache
// when B is exactly a module that has it in its dict, and then only when it
// is a function whose code is compiled to the accepted function that the
// picker resolved the attribute to (Global.AttrFuncs). The interpreter
// otherwise loads whatever the attribute is.
func (fg *funcGen) moduleAttr(pc, A, B, C int) error {
	ti := &fg.fn.Instrs[pc]
	attr, owner := ti.Attr, fg.slot(pc, B).Type
	if attr == "" || attr != fg.co.Names[C] {
		return fmt.Errorf("the attribute %q of %s is not the instruction's name %q", attr, owner, fg.co.Names[C])
	}
	target, err := fg.moduleAttrFunc(owner, attr)
	if err != nil {
		return err
	}
	callee := fg.g.byFunc[target]
	if callee == nil {
		return fmt.Errorf("%s.%s is not a function of the program", owner.Name, attr)
	}
	if ti.Result.Kind != KindFunc {
		return fmt.Errorf("%s.%s gives %s", owner.Name, attr, ti.Result)
	}
	fg.line("%s, %s = aotrt.LoadModuleAttr(ts, f, %d, %d, %s)", fg.scratch("v"), fg.scratch("ok"), pc, C, fg.regVar(B, KindModule))
	fg.stopIf(StopModuleAttr, "!ok", pc)
	fg.stopIf(StopModuleAttr, fmt.Sprintf("aotrt.Callee(v, &%s) == nil", callee.funcVar()), pc)
	fg.assign(A, KindFunc, "v")
	return nil
}

// moduleAttrFunc returns the typed form of the attribute attr of the module
// owner (a KindModule) that the function reads: the one of the globals of
// that module, which all have the same Attrs and AttrFuncs. The module is
// known by the name of its Type, the first name of Global.Module other than
// __main__.
func (fg *funcGen) moduleAttrFunc(owner Type, attr string) (*Function, error) {
	var found *Function
	for i := range fg.fn.Globals {
		g := &fg.fn.Globals[i]
		if g.Kind != GlobalModule || g.Module == nil || moduleDisplayName(g.Module.Names) != owner.Name {
			continue
		}
		if len(g.AttrFuncs) != len(g.Attrs) {
			return nil, fmt.Errorf("the global %s has %d attributes and %d functions", g.Name, len(g.Attrs), len(g.AttrFuncs))
		}
		for j, a := range g.Attrs {
			if a != attr {
				continue
			}
			fn := g.AttrFuncs[j]
			switch {
			case fn == nil:
				return nil, fmt.Errorf("%s.%s has no typed form", owner.Name, attr)
			case found != nil && found != fn:
				return nil, fmt.Errorf("%s.%s resolves to two functions", owner.Name, attr)
			}
			found = fn
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no global of %s has the attribute %s", owner, attr)
	}
	return found, nil
}

// move writes Move A = B.
func (fg *funcGen) move(pc, A, B int) {
	if A == B {
		return
	}
	k := fg.kind(pc, B)
	switch k {
	case KindRange:
		for _, part := range []string{"lo", "hi", "st"} {
			fg.line("%s = %s", fg.declare(tempName(A, k, part), "int64"), fg.use(tempName(B, k, part), "int64"))
		}
	case KindRangeIter:
		for _, part := range []string{"nx", "sp", "ln"} {
			fg.line("%s = %s", fg.declare(tempName(A, k, part), "int64"), fg.use(tempName(B, k, part), "int64"))
		}
	case KindListIter, KindTupleIter:
		seq, index := fg.iterVars(B, k)
		fg.line("%s, %s = %s, %s", fg.declare(tempName(A, k, "sq"), "aotrt.Value"), fg.declare(tempName(A, k, "ix"), "int64"), seq, index)
	case KindNone, KindNull:
		fg.assign(A, k, "")
	default:
		fg.assign(A, k, fg.regVar(B, k))
	}
}

// loadConst writes LoadConst A = c.
func (fg *funcGen) loadConst(A int, c bytecode.Const) error {
	switch c.Kind {
	case bytecode.ConstNone:
		fg.assign(A, KindNone, "")
	case bytecode.ConstBool:
		fg.assign(A, KindBool, strconv.FormatBool(c.Bool))
	case bytecode.ConstInt:
		if c.Big != nil {
			return fmt.Errorf("an int constant past int64")
		}
		fg.assign(A, KindInt, strconv.FormatInt(c.Int, 10))
	case bytecode.ConstFloat:
		fg.assign(A, KindFloat, fg.floatLit(c.Float))
	default:
		return fmt.Errorf("a constant of kind %d", c.Kind)
	}
	return nil
}

// floatLit returns the Go expression of the float x, with its bits: a
// decimal literal that converts to x for a positive zero and a normal
// number, math.Float64frombits otherwise.
func (fg *funcGen) floatLit(x float64) string {
	if x == 0 && !math.Signbit(x) || !math.IsInf(x, 0) && !math.IsNaN(x) && math.Abs(x) >= 0x1p-1022 {
		s := strconv.FormatFloat(x, 'g', -1, 64)
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		return s
	}
	fg.g.useMath = true
	return fmt.Sprintf("math.Float64frombits(0x%016x)", math.Float64bits(x))
}

// unary writes Negative, Intrinsic1 (+x) and Invert.
func (fg *funcGen) unary(pc int, op bytecode.Op, A, B int, res Kind) error {
	k := fg.kind(pc, B)
	switch {
	case op == bytecode.OpInvert && k == KindInt:
		fg.assign(A, KindInt, "^"+fg.data(pc, B))
	case k == KindFloat && op == bytecode.OpNegative:
		fg.assign(A, KindFloat, "-"+fg.data(pc, B))
	case k == KindFloat && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindFloat, fg.data(pc, B))
	case k == KindInt && op == bytecode.OpNegative:
		fg.line("%s, %s = aotrt.NegInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, B))
		fg.stopIf(StopIntOverflow, "!ok", pc)
		fg.assign(A, KindInt, "xi")
	case k == KindInt && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindInt, fg.data(pc, B))
	case k == KindBool && op == bytecode.OpNegative:
		fg.assign(A, KindInt, "-"+fg.intOf(pc, B))
	case k == KindBool && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindInt, fg.intOf(pc, B))
	default:
		return fmt.Errorf("%s of %s", op, k)
	}
	if res != KindInt && res != KindFloat {
		return fmt.Errorf("%s of %s gives %s", op, k, res)
	}
	return nil
}

// binary writes the binary operation op (its base: Add for InplaceAdd) of
// registers B and C into A, whose result kind is res.
func (fg *funcGen) binary(pc int, op bytecode.Op, A, B, C int, res Kind) error {
	lk, rk := fg.kind(pc, B), fg.kind(pc, C)
	floats := lk == KindFloat && rk == KindFloat
	switch res {
	case KindFloat:
		if op == bytecode.OpTrueDivide && lk != KindFloat && rk != KindFloat {
			// int / int: the quotient of the doubles, where both convert
			// exactly (long_true_divide's fast path).
			a, b := fg.intOf(pc, B), fg.intOf(pc, C)
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			var wide []string
			if lk == KindInt {
				wide = append(wide, "!aotrt.Exact53("+a+")")
			}
			if rk == KindInt {
				wide = append(wide, "!aotrt.Exact53("+b+")")
			}
			if len(wide) > 0 {
				fg.stopIf(StopWideDivide, strings.Join(wide, " || "), pc)
			}
			fg.assign(A, KindFloat, fmt.Sprintf("float64(%s) / float64(%s)", a, b))
			return nil
		}
		a, b := fg.floatOf(pc, B), fg.floatOf(pc, C)
		nan2 := fmt.Sprintf("%s != %s && %s != %s", a, a, b, b)
		// Two NaN operands: the result is the one that the machine code
		// puts first, which may not be the interpreter's. One register
		// twice is one NaN.
		floats = floats && B != C
		xf := fg.scratch("xf")
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide:
			if op == bytecode.OpTrueDivide {
				fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			}
			switch op {
			case bytecode.OpAdd:
				fg.line("%s = %s + %s", xf, a, b)
			case bytecode.OpSubtract:
				fg.line("%s = %s - %s", xf, a, b)
			case bytecode.OpMultiply:
				// Converted, so that Go fuses it with no addition.
				fg.line("%s = float64(%s * %s)", xf, a, b)
			case bytecode.OpTrueDivide:
				fg.line("%s = %s / %s", xf, a, b)
			}
			if floats {
				fg.stopIf(StopNaNOperands, fmt.Sprintf("%s != %s && %s", xf, xf, nan2), pc)
			}
		case bytecode.OpFloorDivide, bytecode.OpRemainder:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			if floats {
				fg.stopIf(StopNaNOperands, nan2, pc)
			}
			name := "FloatFloorDiv"
			if op == bytecode.OpRemainder {
				name = "FloatRem"
			}
			fg.line("%s, _ = aotrt.%s(%s, %s)", xf, name, a, b)
		case bytecode.OpPower:
			if floats {
				fg.stopIf(StopNaNOperands, nan2, pc)
			}
			fg.line("%s, %s = aotrt.FloatPow(%s, %s)", xf, fg.scratch("ok"), a, b)
			fg.stopIf(StopFloatPow, "!ok", pc)
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindFloat, "xf")
	case KindInt:
		a, b := fg.intOf(pc, B), fg.intOf(pc, C)
		xi := fg.scratch("xi")
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply:
			name := map[bytecode.Op]string{bytecode.OpAdd: "AddInt", bytecode.OpSubtract: "SubInt", bytecode.OpMultiply: "MulInt"}[op]
			fg.line("%s, %s = aotrt.%s(%s, %s)", xi, fg.scratch("ok"), name, a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpFloorDivide:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			fg.line("%s, %s = aotrt.FloorDivInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpRemainder:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			fg.line("%s = aotrt.ModInt(%s, %s)", xi, a, b)
		case bytecode.OpPower:
			fg.stopIf(StopNegativeExponent, b+" < 0", pc)
			fg.line("%s, %s = aotrt.PowInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpLshift:
			fg.stopIf(StopNegativeShift, b+" < 0", pc)
			fg.line("%s, %s = aotrt.LshiftInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpRshift:
			fg.stopIf(StopNegativeShift, b+" < 0", pc)
			fg.line("%s = aotrt.RshiftInt(%s, %s)", xi, a, b)
		case bytecode.OpAnd:
			fg.line("%s = %s & %s", xi, a, b)
		case bytecode.OpOr:
			fg.line("%s = %s | %s", xi, a, b)
		case bytecode.OpXor:
			fg.line("%s = %s ^ %s", xi, a, b)
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindInt, "xi")
	case KindBool:
		a, b := fg.data(pc, B), fg.data(pc, C)
		var e string
		switch op {
		case bytecode.OpAnd:
			e = a + " && " + b
		case bytecode.OpOr:
			e = a + " || " + b
		case bytecode.OpXor:
			e = a + " != " + b
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindBool, e)
	default:
		return fmt.Errorf("%s gives %s", op, res)
	}
	return nil
}

// compareOps are the Go operators and the aotrt constants of the
// comparisons, and the reflection of each.
var compareOps = map[bytecode.Op]struct {
	goOp, cmp string
	reflected bytecode.Op
}{
	bytecode.OpLt: {"<", "CmpLt", bytecode.OpGt},
	bytecode.OpLe: {"<=", "CmpLe", bytecode.OpGe},
	bytecode.OpGt: {">", "CmpGt", bytecode.OpLt},
	bytecode.OpGe: {">=", "CmpGe", bytecode.OpLe},
	bytecode.OpEq: {"==", "CmpEq", bytecode.OpEq},
	bytecode.OpNe: {"!=", "CmpNe", bytecode.OpNe},
}

// compare writes the comparison op of registers B and C into A.
func (fg *funcGen) compare(pc int, op bytecode.Op, A, B, C int) error {
	lk, rk := fg.kind(pc, B), fg.kind(pc, C)
	cop := compareOps[op]
	switch {
	case lk == KindNone || rk == KindNone:
		if op != bytecode.OpEq && op != bytecode.OpNe {
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		// PyObject_RichCompare, which counts the C recursion; None equals
		// only None (object's identity).
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
		fg.assign(A, KindBool, strconv.FormatBool((lk == rk) == (op == bytecode.OpEq)))
	case lk == KindBool || rk == KindBool:
		// PyObject_RichCompare too (a bool is not an exact int):
		// long_richcompare, or float_richcompare of a float and 0 or 1.
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
		if lk == KindFloat || rk == KindFloat {
			fg.assign(A, KindBool, fg.floatOf(pc, B)+" "+cop.goOp+" "+fg.floatOf(pc, C))
		} else {
			fg.assign(A, KindBool, fg.intOf(pc, B)+" "+cop.goOp+" "+fg.intOf(pc, C))
		}
	case lk == rk:
		fg.assign(A, KindBool, fg.data(pc, B)+" "+cop.goOp+" "+fg.data(pc, C))
	default:
		// A float and an int: float_richcompare, of the float and the int
		// with the operator reflected when the int is on the left. Its
		// comparison of the doubles is exact for an int of at most 48
		// bits or a float that is not finite; otherwise the runtime calls
		// it.
		x, i := fg.data(pc, B), fg.data(pc, C)
		e := x + " " + cop.goOp + " float64(" + i + ")"
		fop := op
		if lk == KindInt {
			x, i = i, x
			e = "float64(" + i + ") " + cop.goOp + " " + x
			fop = cop.reflected
		}
		xb := fg.scratch("xb")
		fg.line("if aotrt.Small48(%s) || !aotrt.Finite(%s) {\n%s = %s\n} else if %s, %s = aotrt.CompareFloatInt(ts, %s, %s, aotrt.%s); !ok {\n%s\n}",
			i, x, xb, e, xb, fg.scratch("ok"), x, i, compareOps[fop].cmp, fg.gotoStop(StopCRecursion, pc, fmt.Sprintf("s%d", pc)))
		fg.stops[pc] = true
		fg.assign(A, KindBool, "xb")
	}
	return nil
}

// call writes Call A = B(B+2, ..., B+1+C).
func (fg *funcGen) call(pc, A, B, C int) error {
	ti := &fg.fn.Instrs[pc]
	call := ti.Call
	if call == nil || len(call.Args) != C {
		return fmt.Errorf("no call target")
	}
	args := make([]int, C)
	for i := range args {
		args[i] = B + 2 + i
	}
	switch call.Kind {
	case CallFunc:
		return fg.callFunc(pc, A, B, args, call)
	case CallMath:
		if err := fg.callMath(pc, A, B, args, call); err != nil {
			return err
		}
	case CallBuiltin:
		if err := fg.callBuiltin(pc, A, B, args, call); err != nil {
			return err
		}
	default:
		return fmt.Errorf("a call of kind %s", call.Kind)
	}
	if call.Kind == CallBuiltin && call.Name == "len" {
		// CALL_LEN has no _CHECK_PERIODIC (bytecodes.c): callBuiltin
		// writes the check of the first run of len, a generic CALL.
		return nil
	}
	fg.pendingAfter(pc)
	return nil
}

// pendingAfter writes the check that ends the interpreter's call of a
// builtin at pc (_CHECK_PERIODIC): the work is done with the call's result
// written, and the code goes on at the next instruction, at q<pc>.
func (fg *funcGen) pendingAfter(pc int) {
	fg.line("if aotrt.Pending(ts) {\ngoto p%d\n}\nq%d:", pc, pc)
	fmt.Fprintf(&fg.tail, "p%d:\n", pc)
	fg.pendingWork(pc, pc+1, pc+1, fmt.Sprintf("q%d", pc))
}

// pendingWork writes, at the block p<pc> of the tail, the pending work of
// the check of the eval breaker at instruction pc, which the code has found
// set: the state before instruction state is written, and aotrt.DoPending
// does the work as the interpreter does it at pc. An exception unwinds the
// frame from pc. When the work wrote a local through a frame object's
// f_locals (StopPendingLocals), or turned monitoring or a step budget on
// (StopPendingBreaker), the frame continues in the interpreter at the
// instruction next (the block w<pc>). Otherwise the code goes on at the
// label resume, with the values it holds: the work assigns none of the
// code's variables, so that what the Go compiler proves of them in a loop,
// such as the bounds of a counter, holds on, and none of them is used after
// the call of DoPending, so that the code that goes on keeps them where it
// had them. The caller writes the label p<pc>.
func (fg *funcGen) pendingWork(pc, state, next int, resume string) {
	w := &fg.tail
	stop := fmt.Sprintf("w%d", pc)
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountPending(%d, %d)\n", fg.gf.index, pc)
	}
	fg.writeState(w, state)
	fmt.Fprintf(w, "switch aotrt.DoPending(ts, f, %d, %d) {\ncase aotrt.PendingRaised:\nreturn %s\ncase aotrt.PendingLocals:\n%s\ncase aotrt.PendingBreaker:\n%s\n}\ngoto %s\n",
		pc, fg.nloc, fg.unwind(pc), fg.gotoStop(StopPendingLocals, pc, stop), fg.gotoStop(StopPendingBreaker, pc, stop), resume)
	fmt.Fprintf(w, "%s:\nreturn %s\n", stop, fg.afterAt(pc, next))
}

// callFunc writes the call of an accepted function.
func (fg *funcGen) callFunc(pc, A, B int, args []int, call *Call) error {
	callee := fg.g.byFunc[call.Func]
	if callee == nil {
		return fmt.Errorf("the callee %s is not a function of the program", call.Name)
	}
	if len(args) != len(callee.fn.Params) {
		return fmt.Errorf("%d arguments for %d parameters", len(args), len(callee.fn.Params))
	}
	// StopCallee: the callable is not the function that the code was
	// compiled for, or the Python recursion has no room: the interpreter
	// makes the call, from the state before it.
	fg.line("%s = aotrt.Callee(%s, &%s)", fg.scratch("callee"), fg.regVar(B, KindFunc), callee.funcVar())
	fg.stopIf(StopCallee, "callee == nil || !aotrt.CanCall(ts)", pc)
	argExprs := []string{"ts", "callee"}
	for i, r := range args {
		if fg.kind(pc, r) != callee.fn.Params[i].Kind {
			return fmt.Errorf("argument %d is %s for a parameter %s", i, fg.kind(pc, r), callee.fn.Params[i])
		}
		argExprs = append(argExprs, fg.data(pc, r))
	}
	// The code that the callee runs can read the frame's locals and its
	// line (a frame object, a traceback): the frame gets them. The
	// temporaries are written only when the frame goes on in the
	// interpreter after the call: those live after it, and the result.
	fg.writeLocals(&fg.body, pc, fg.dirty[pc])
	fg.line("aotrt.SetPC(f, %d)", pc)
	fg.line("%s = %s(%s)", fg.scratch("r"), callee.body(), strings.Join(argExprs, ", "))
	var live bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveAfter {
		fg.setReg(&live, int(r), fg.slot(pc, int(r)).Type)
	}
	res := call.Result.Kind
	// StopCallError and StopCallResult.
	failed := fmt.Sprintf("if r.IsNULL() {\n%sreturn %s\n}\n%s%saotrt.SetValue(f, %d, r)\nreturn %s",
		fg.countKind(StopCallError, pc), fg.unwind(pc), fg.countKind(StopCallResult, pc), live.String(), A, fg.after(pc))
	var x string
	switch res {
	case KindNever:
		fg.line("%s", failed)
		return nil
	case KindInt:
		x = fg.scratch("xi")
		fg.line("%s, %s = aotrt.AsInt(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindFloat:
		x = fg.scratch("xf")
		fg.line("%s, %s = aotrt.AsFloat(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindBool:
		x = fg.scratch("xb")
		fg.line("%s, %s = aotrt.AsBool(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindNone:
		fg.line("if !aotrt.IsNone(r) {\n%s\n}", failed)
	case KindList, KindTuple:
		x = fg.scratch("xl")
		fg.line("%s, %s = aotrt.As%s(r)", x, fg.scratch("ok"), seqName(res))
		fg.line("if !ok {\n%s\n}", failed)
	default:
		return fmt.Errorf("a call that returns %s", res)
	}
	// The block of the stops after the call.
	fmt.Fprintf(&fg.tail, "c%d:\n%s", pc, live.String())
	switch res {
	case KindNone:
		fmt.Fprintf(&fg.tail, "aotrt.SetNone(f, %d)\n", A)
	case KindInt:
		fmt.Fprintf(&fg.tail, "aotrt.SetInt(f, %d, xi)\n", A)
	case KindFloat:
		fmt.Fprintf(&fg.tail, "aotrt.SetFloat(f, %d, xf)\n", A)
	case KindBool:
		fmt.Fprintf(&fg.tail, "aotrt.SetBool(f, %d, xb)\n", A)
	case KindList, KindTuple:
		fmt.Fprintf(&fg.tail, "aotrt.SetValue(f, %d, xl)\n", A)
	}
	fmt.Fprintf(&fg.tail, "return %s\n", fg.after(pc))
	// StopCallLocals: the locals of the frame, which code that ran
	// during the call may have written through a frame object's f_locals.
	if reload := fg.reloadLocals(pc, A); reload != "" {
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", reload)
	}
	// StopCallBreaker: monitoring or a step budget, which the callee may
	// have turned on.
	fg.line("if aotrt.NoEntry(ts) {\n%s\n}", fg.gotoStop(StopCallBreaker, pc, fmt.Sprintf("c%d", pc)))
	if res == KindNone {
		fg.assign(A, KindNone, "")
	} else {
		fg.assign(A, res, x)
	}
	return nil
}

// reloadLocals returns the code that reloads from the frame the locals of
// the state before the call at pc, except register skip, the call's
// result, after code that ran during the call may have written them through
// a frame object's f_locals: a local whose value does not have the
// representation of its type, or that is bound where the compiled code has
// it unbound or the other way, stops (StopCallLocals).
func (fg *funcGen) reloadLocals(pc, skip int) string {
	var reload bytes.Buffer
	for r := 0; r < fg.nloc; r++ {
		if r == skip {
			continue
		}
		t := fg.fn.Locals[r]
		s := fg.slot(pc, r)
		switch {
		case t.Kind == KindNever || s.Binding == Unset:
			fmt.Fprintf(&reload, "if !aotrt.Local(f, %d).IsNULL() {\n%s\n}\n", r, fg.gotoStop(StopCallLocals, pc, fmt.Sprintf("c%d", pc)))
		case s.Binding == Set:
			reload.WriteString(fg.reloadLocal(r, t.Kind, fmt.Sprintf("aotrt.Local(f, %d)", r), pc))
		default:
			flag := fg.use(fg.flagName(r), "bool")
			fmt.Fprintf(&reload, "%s = aotrt.Local(f, %d)\nif %s.IsNULL() == %s {\n%s\n}\nif %s {\n%s}\n",
				fg.scratch("v"), r, "v", flag, fg.gotoStop(StopCallLocals, pc, fmt.Sprintf("c%d", pc)), flag, fg.reloadLocal(r, t.Kind, "v", pc))
		}
	}
	return reload.String()
}

// reloadLocal returns the code that takes local r, of kind k, from the
// frame's value v after a call, and goes to the block c<pc> when v does not
// have the representation of k.
func (fg *funcGen) reloadLocal(r int, k Kind, v string, pc int) string {
	switch k {
	case KindNone:
		return fmt.Sprintf("if !aotrt.IsNone(%s) {\n%s\n}\n", v, fg.gotoStop(StopCallLocals, pc, fmt.Sprintf("c%d", pc)))
	case KindInt, KindFloat, KindBool, KindList, KindTuple:
		as := map[Kind]string{KindInt: "AsInt", KindFloat: "AsFloat", KindBool: "AsBool", KindList: "AsList", KindTuple: "AsTuple"}[k]
		return fmt.Sprintf("if %s, %s = aotrt.%s(%s); !ok {\n%s\n}\n", fg.regVar(r, k), fg.scratch("ok"), as, v, fg.gotoStop(StopCallLocals, pc, fmt.Sprintf("c%d", pc)))
	}
	panic(fmt.Sprintf("aot: a local of %s", k))
}

// mathConst is the aotrt constant of the math function name.
func mathConst(name string) string {
	return "aotrt.Math" + strings.ToUpper(name[:1]) + name[1:]
}

// fillCall writes the test of cache, the cache condition of the hit of the
// Call at pc of a builtin function (a math function, abs, min, max or len) whose
// callable is in register B and whose arguments are in args, and the first
// run of the Call where it does not hold. The interpreter's first run of a
// Call whose cache is empty fills the cache and then makes the call on its
// generic path, which counts the C recursion n times, one inside the other:
// the code stops before the fill where that would raise RecursionError
// (StopCRecursion, aotrt.FillRoom); otherwise it writes the call's
// registers (the callable, the NULL of the self slot and the arguments: the
// fill and its dry run read them, as the interpreter's do), fills the cache
// with the interpreter's own code (fill), and stops where the cache is not
// the hit after all (StopCallCache). Then the hit's tests that follow hold,
// and the code computes the call as at the hit, or, where first is not nil,
// what first writes at the end of the block of the first run: the first run
// of len computes the length and checks the eval breaker there, which its
// hit does not. fillCall reports whether it wrote that block. Nothing else of the frame
// is written: no Python code runs in the fill. The registers are
// temporaries, which the code writes to the frame only here and where it
// stops; the interpreter's run of the Call has the same values there. (A
// Call whose registers were locals would stop at its first run.)
func (fg *funcGen) fillCall(pc, B int, args []int, cache, fill string, n int, first func()) bool {
	regs := append([]int{B, B + 1}, args...)
	for _, r := range regs {
		if r < fg.nloc {
			fg.stopIf(StopCallCache, "!"+cache, pc)
			return false
		}
	}
	fg.line("if !%s {", cache)
	fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.FillRoom(ts, %d)", n), pc)
	for _, r := range regs {
		fg.setReg(&fg.body, r, fg.slot(pc, r).Type)
	}
	fg.stopIf(StopCallCache, "!"+fill, pc)
	if first != nil {
		first()
	}
	fg.line("}")
	return true
}

// callMath writes the call of a function of the math module.
func (fg *funcGen) callMath(pc, A, B int, args []int, call *Call) error {
	m := mathConst(call.Name)
	// The callable (StopMathAttr: the attribute was math's function when it
	// was loaded, but the call tests what the register holds), the cache
	// of the CALL, or its first run, and the C recursion of its hit (and of
	// int.__floor__ and int.__ceil__, which the generic call of the first
	// run counts after the call's own count). The runtime's functions below
	// test the hit again.
	fg.stopIf(StopMathAttr, fmt.Sprintf("!aotrt.IsMath(%s, %s)", fg.regVar(B, KindMathFunc), m), pc)
	intFloor := (call.Name == "floor" || call.Name == "ceil") && fg.kind(pc, args[0]) != KindFloat
	depth := 1
	if intFloor {
		depth = 2
	}
	fg.fillCall(pc, B, args, fmt.Sprintf("aotrt.MathCache(f, %d, %s)", pc, m), fmt.Sprintf("aotrt.MathFill(ts, f, %d, %s)", pc, m), depth, nil)
	if intFloor {
		// int.__floor__ and int.__ceil__ count the C recursion as a
		// comparison does, after the call's own count.
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
	} else {
		fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.MathRoom(ts, %s)", m), pc)
	}
	switch call.Name {
	case "floor", "ceil":
		if !intFloor {
			fg.line("%s, %s = aotrt.MathToInt(ts, f, %d, %s, %s)", fg.scratch("xi"), fg.scratch("ok"), pc, m, fg.data(pc, args[0]))
			fg.stopIf(StopIntConversion, "!ok", pc)
			fg.assign(A, KindInt, "xi")
			return nil
		}
		// int.__floor__ and int.__ceil__ return the int (aotrt.MathOfInt's
		// conditions, tested above one by one).
		fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		return nil
	case "isfinite", "isinf", "isnan":
		fg.line("%s, %s = aotrt.MathTest(ts, f, %d, %s, %s)", fg.scratch("xb"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]))
		fg.stopIf(StopCallCache, "!ok", pc)
		fg.assign(A, KindBool, "xb")
		return nil
	case "atan2", "copysign", "fmod", "pow":
		if len(args) != 2 {
			return fmt.Errorf("math.%s of %d arguments", call.Name, len(args))
		}
		fg.line("%s, %s = aotrt.Math2(ts, f, %d, %s, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]), fg.floatOf(pc, args[1]))
	case "sqrt":
		fg.line("%s, %s = aotrt.Sqrt(ts, f, %d, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, fg.floatOf(pc, args[0]))
	case "log", "log2", "log10":
		if k := fg.kind(pc, args[0]); k == KindInt || k == KindBool {
			// loghelper's int path.
			fg.line("%s, %s = aotrt.MathLogInt(ts, f, %d, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.intOf(pc, args[0]))
			break
		}
		fallthrough
	default:
		if mathFuncs[call.Name] == nil || len(args) != 1 {
			return fmt.Errorf("math.%s of %d arguments", call.Name, len(args))
		}
		fg.line("%s, %s = aotrt.Math1(ts, f, %d, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]))
	}
	kind := StopMathError
	if mathFuncs[call.Name] != nil && mathFuncs[call.Name].Stop == 0 {
		// copysign and fabs cannot fail: ok is false only where the hit,
		// tested above, is not.
		kind = StopCallCache
	}
	fg.stopIf(kind, "!ok", pc)
	fg.assign(A, KindFloat, "xf")
	return nil
}

// callBuiltin writes the call of a builtin.
func (fg *funcGen) callBuiltin(pc, A, B int, args []int, call *Call) error {
	callable := fg.regVar(B, KindBuiltin)
	is := func(b string) string { return fmt.Sprintf("!aotrt.IsBuiltin(%s, aotrt.Builtin%s)", callable, b) }
	switch call.Name {
	case "range":
		fg.stopIf(StopGlobal, is("Range"), pc)
		lo, hi, st := "0", "", "1"
		switch len(args) {
		case 1:
			hi = fg.intOf(pc, args[0])
		case 2, 3:
			lo, hi = fg.intOf(pc, args[0]), fg.intOf(pc, args[1])
			if len(args) == 3 {
				st = fg.intOf(pc, args[2])
				fg.stopIf(StopRangeZeroStep, st+" == 0", pc)
			}
		default:
			return fmt.Errorf("range of %d arguments", len(args))
		}
		fg.line("%s, %s, %s = %s, %s, %s", fg.declare(tempName(A, KindRange, "lo"), "int64"), fg.declare(tempName(A, KindRange, "hi"), "int64"),
			fg.declare(tempName(A, KindRange, "st"), "int64"), lo, hi, st)
		if A < fg.nloc {
			return fmt.Errorf("a range in a local")
		}
	case "int":
		fg.stopIf(StopGlobal, is("Int"), pc)
		switch fg.kind(pc, args[0]) {
		case KindFloat:
			fg.line("%s, %s = aotrt.FloatToInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, args[0]))
			fg.stopIf(StopIntConversion, "!ok", pc)
			fg.assign(A, KindInt, "xi")
		default:
			fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		}
	case "float":
		fg.stopIf(StopGlobal, is("Float"), pc)
		fg.assign(A, KindFloat, fg.floatOf(pc, args[0]))
	case "bool":
		fg.stopIf(StopGlobal, is("Bool"), pc)
		if fg.kind(pc, args[0]) == KindNone {
			fg.assign(A, KindBool, "false")
		} else {
			fg.assign(A, KindBool, fg.truth(pc, args[0]))
		}
	case "abs":
		// The callable (StopGlobal: the call tests what the global's
		// register holds), CALL_BUILTIN_O's cache, or the first run of the
		// call, and the C recursion of its hit.
		fg.stopIf(StopGlobal, is("Abs"), pc)
		fg.fillCall(pc, B, args, fmt.Sprintf("aotrt.CacheO(f, %d)", pc), fmt.Sprintf("aotrt.FillO(ts, f, %d)", pc), 1, nil)
		fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
		switch fg.kind(pc, args[0]) {
		case KindInt:
			fg.line("%s, %s = aotrt.AbsInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, args[0]))
			fg.stopIf(StopIntOverflow, "!ok", pc)
			fg.assign(A, KindInt, "xi")
		case KindBool:
			fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		case KindFloat:
			fg.g.useMath = true
			fg.assign(A, KindFloat, "math.Abs("+fg.data(pc, args[0])+")")
		}
	case "min", "max":
		name := "Min"
		goOp := "<"
		if call.Name == "max" {
			name, goOp = "Max", ">"
		}
		// min_max: the second argument when it compares less (greater)
		// than the first, through PyObject_RichCompareBool. The first run
		// of the call counts the C recursion in cfunction_vectorcall, and
		// again in the comparison.
		fg.stopIf(StopGlobal, is(name), pc)
		fg.fillCall(pc, B, args, fmt.Sprintf("aotrt.HitFastKw(f, %d)", pc), fmt.Sprintf("aotrt.FillFastKw(ts, f, %d)", pc), 2, nil)
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
		k := fg.kind(pc, args[0])
		a, b := fg.data(pc, args[0]), fg.data(pc, args[1])
		ca, cb := a, b
		if k == KindBool {
			ca, cb = fg.intOf(pc, args[0]), fg.intOf(pc, args[1])
		}
		x := map[Kind]string{KindInt: "xi", KindFloat: "xf", KindBool: "xb"}[k]
		fg.line("%s = %s\nif %s %s %s {\n%s = %s\n}", fg.scratch(x), a, cb, goOp, ca, x, b)
		fg.assign(A, k, x)
	case "len":
		// CALL_LEN's cache, which compiled code refills where the frame
		// sweep dropped it, as the interpreter does (RefillLen), or the
		// first run of the call, whose generic call counts the C recursion
		// once and ends with CALL's _CHECK_PERIODIC: the block of the first
		// run computes the length, makes that check and goes on after the
		// call, at q<pc>. The hit counts no recursion and has no such check
		// (bytecodes.c), so it goes on without one.
		fg.stopIf(StopGlobal, is("Len"), pc)
		k := fg.kind(pc, args[0])
		length := func() {
			fg.assign(A, KindInt, fmt.Sprintf("aotrt.%sLen(%s)", seqName(k), fg.regVar(args[0], k)))
		}
		hit := fmt.Sprintf("(aotrt.HitLen(f, %d, %s) || aotrt.RefillLen(ts, f, %d, %s))", pc, callable, pc, callable)
		first := fg.fillCall(pc, B, args, hit, fmt.Sprintf("aotrt.FillLen(ts, f, %d)", pc), 1, func() {
			length()
			fg.line("if aotrt.Pending(ts) {\ngoto p%d\n}\ngoto q%d", pc, pc)
		})
		length()
		if first {
			fg.line("q%d:", pc)
			fmt.Fprintf(&fg.tail, "p%d:\n", pc)
			fg.pendingWork(pc, pc+1, pc+1, fmt.Sprintf("q%d", pc))
		}
	default:
		return fmt.Errorf("the builtin %s", call.Name)
	}
	return nil
}

// ret writes Return A.
func (fg *funcGen) ret(pc, A int) {
	var dirty bytes.Buffer
	fg.writeLocals(&dirty, pc, fg.dirty[pc])
	if dirty.Len() > 0 {
		// A frame object of the frame takes the locals.
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", dirty.String())
	}
	fg.line("aotrt.Pop(ts, f, %d)", pc)
	switch k := fg.kind(pc, A); k {
	case KindInt:
		fg.line("return aotrt.Int(%s)", fg.data(pc, A))
	case KindFloat:
		fg.line("return aotrt.Float(%s)", fg.data(pc, A))
	case KindBool:
		fg.line("return aotrt.Bool(%s)", fg.data(pc, A))
	case KindList, KindTuple:
		fg.line("return %s", fg.data(pc, A))
	default:
		fg.line("return aotrt.None()")
	}
}
