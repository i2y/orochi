package aot

// This file is the Go generator of compiled code: it translates the typed
// form of the functions of a program (typed.go) to Go that runs on package
// aotrt. rules.go has the rules by which the instructions are compiled,
// gen_core.go the Go of the operations on numbers, lists and tuples and of
// the calls, layout.go how the Go holds the values of each kind.
//
// # The Go of a function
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
//
// # How to add an operation
//
// An operation is added in a file of its own, as ord.go adds ord(c):
//
//   - A rule: the operations of the bytecode that it is for; infer, which
//     says for the types of the operands what the compiled code does; and
//     emit, which writes the Go. The list at the end of rules.go gets one
//     line for the rules of the file. The rules of an operation are tried in
//     the order of that list, and the first that accepts compiles it.
//   - What the Go calls: functions in package aotrt and in internal/vm, in
//     files of their own too. aotrt.go, quick.go and ops.go there have many.
//   - A row in layouts for a new kind, a line in stopNames and a comment in
//     typed.go for a new StopKind, the name in Builtins for a builtin.
//   - Tests: functions in testdata/gen that do the operation on each type
//     that the rule accepts. `go generate ./internal/aot/gentest` compiles
//     them, and TestDifferential there runs each function interpreted and
//     compiled on the values of its pools and compares. Each StopKind must
//     hold in some test (TestMain).
//
// Write down first what the interpreter does for the instruction
// (internal/vm, ceval_fast.go and ceval_loop.go) in each case: the types, the
// results, what raises, what has already happened when it raises, whether
// Python code can run. Then choose the class of the operation (opClass):
//
//   - opTyped: the Go computes what the interpreter computes, runs no Python
//     code and raises nothing. Where the interpreter would do either, or has
//     a result of another type, the Go stops before the instruction
//     (stopIf), and the interpreter does it. Such an operation needs nothing
//     of the frame, so all code can have it; the few parts that a frame has
//     and frameless code has not (the check of the closure, the check of
//     pending work) are in primitives like loadName and builtinCall, or stand
//     under framed().
//   - opGeneric: the Go calls the function that the interpreter calls for
//     the instruction (aotrt/ops.go), which can run any Python code and
//     raise: generic writes that call and all that belongs around it. Only
//     code with a frame can have it.
//   - opLeave: there is no Go; the code stops before the instruction.
//
// The rule that decides everything: when a stop holds, nothing of the
// instruction has happened. The interpreter does the whole instruction
// again. So every test comes before the first effect, and a stop may stand
// after an effect only at the next instruction.
//
// # What infer can ask and say
//
// infer gets the state before the instruction and the instruction. It is
// called again and again until the types no longer change, with types that
// only grow (Join): it must be a function of its arguments, and accept with
// a wider or an equal type whatever it accepted before with narrower ones, or
// refuse. The operands A, B and C are registers as the comments of package
// bytecode say; a register can be a local variable as well as a temporary.
//
//	st.typ(r)       the type of register r
//	st.data(r)      the same, for an operand that must be data; false when it is not
//	st.scalar(r)    the same, for an int, a float, a bool or None
//	st.constant(r)  the constant that r holds, when the code just loaded one
//	st.call(in)     the callee and the types of the arguments of a Call
//	st.name(i)      a name of the code (co_names)
//	st.refuse(...)  why the instruction is not compiled, for the report
//
// It returns an opInfo: Class; Writes, the registers that the instruction
// writes with their types, the one of register A first (Next and Taken for
// those written on one of the two ways only); Stops, all kinds that emit
// tests, in their order; for a Call, what callInfo makes; and Data, anything
// that emit needs. What it returns has to be true of the Go that emit
// writes: the types of Writes are what the code after the instruction relies
// on, and nothing tests them again.
//
// # What emit can use
//
// emit writes the Go of one instruction. The value of a register is in Go
// variables that depend on its kind; emit gets them from these functions and
// never makes their names itself:
//
//	fg.kind(pc, r), fg.slot(pc, r).Type
//	                 the kind and the type of register r before the instruction
//	fg.data(pc, r)   the Go expression of its value: an int64, a float64, a
//	                 bool, or the aotrt.Value for the kinds that are objects
//	fg.box(pc, r)    the expression of its aotrt.Value, for every kind of data
//	fg.intOf, fg.floatOf, fg.truth, fg.isZero
//	                 the int64 of an int or a bool, the float64 of a number,
//	                 the conditions that it is true, or zero
//	fg.partVar(r, kind, part)
//	                 a variable of a kind that has several (layout.go)
//	fg.assign(r, kind, expr)
//	                 writes the expression, of the Go type of kind, to register
//	                 r. The operands may share a register with the results:
//	                 read them all before the first assign.
//	fg.unbox(stop, pc, type, v)
//	                 tests that the Value v is of the type, stops with the kind
//	                 stop where it is not, and returns the expression of its
//	                 value. Everything that comes out of a container, an
//	                 attribute or a call of unknown code goes through it.
//	fg.temp(gotype)  a new variable for the instruction's own use
//	fg.scratch("ok") the bool that receives the second result of the runtime's
//	                 functions
//	fg.line(...)     a line of Go
//	fg.stopIf(kind, cond, pc)
//	                 stops before the instruction pc where cond holds
//	fg.goTo(pc, target)
//	                 the statement that jumps to the instruction target, which
//	                 ends an `if` or stands alone
//	fg.builtinCall(pc, in, name, compute)
//	                 the Call of a builtin: compute writes the builtin's work
//	fg.object(pc, r, kind)
//	                 the object of a function, a module, a class or a builtin in
//	                 register r, which has a variable only where Python code can
//	                 have run since it was loaded (closure.go)
//	fg.generic(pc, op)
//	                 a generic operation
//	fg.framed()      whether the code has the frame f. Without it, a function
//	                 of aotrt that takes a Frame cannot be called.
//
// Rules for the Go: it declares no variable outside a block of its own
// (Go's goto must not jump over a declaration, so all others are declared at
// the top: temp, assign), has no label (they stand at the top level only),
// allocates only what the interpreter's instruction allocates, and writes
// float64(a*b) for a product and float64(a/b) for a quotient, which Go would
// otherwise fuse with an addition.
// A loop over the data of the program that can be long tests aotrt.Breaker
// as the interpreter's own function does, or is not opTyped.

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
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
	// Framed gives every function a frame, also those that need none
	// (Function.Frameless), but not the ones that a generator expression in
	// place calls. For the tests of framed code.
	Framed bool
	// NoLoops leaves out the loops that are compiled on their own, and
	// AllLoops has also those where the interpreter is as fast (Loop.Worth).
	// OnlyLoops takes the interpreter into no other code: it runs every
	// function itself, up to its loops. For tests.
	NoLoops, AllLoops, OnlyLoops bool
	// ForceStops adds aotStopEvery: when it is n > 0, the code stops at one of
	// n tests of a stop, whatever the test says. The interpreter goes on from
	// any stop to the same result. It also has the code test the ranges of the
	// ints (ranges.go). For tests.
	ForceStops bool
	// NoInline makes all calls, also those of small functions. For tests.
	NoInline bool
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
	g := &generator{opts: opts, byFunc: make(map[*Function]*genFunc), globals: make(map[string]*globalVar)}
	names, paths := make(map[string]bool), make(map[string]bool)
	if opts.Framed {
		var program []*Report
		for _, m := range mods {
			if m.Report != nil {
				program = append(program, m.Report)
			}
		}
		g.inPlace = CalledInPlace(program...)
	}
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
			gf := &genFunc{mod: m, fn: fn, id: id, index: len(g.funcs), hash: hash, fast: fn.Frameless && (!opts.Framed || g.inPlace[fn])}
			if gf.fast && fn.plain != nil {
				gf.fn = fn.plain
			}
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
		if fn := gf.fn; len(fn.Instrs) == len(fn.Code.Instrs) {
			// Where a register has not one name, its use says so.
			gf.statics, _ = fn.statics(func(pc int, out map[int32]static) {
				switch ti := fn.Instrs[pc]; {
				case gf.fast:
				case g.runsPython(ti):
					clear(out)
				case g.asksNames(ti):
					out[closureHolds] = static{}
				}
			})
		}
	}
	// The entries are written when the code of all functions says which names
	// it depends on.
	if !opts.NoLoops {
		if err := g.addLoops(mods); err != nil {
			return nil, err
		}
	}
	all := append(slices.Clone(g.funcs), g.loops...)
	g.setTakesFunc(all)
	fgs := make([]*funcGen, len(all))
	for i, gf := range all {
		if gf.wideOf != nil && gf.wideOf.wide == nil {
			continue // the loop was dropped
		}
		fg, err := g.generate(gf)
		if err != nil {
			if gf.loop != nil && !opts.AllLoops {
				g.dropLoop(gf) // the interpreter runs it
				continue
			}
			return nil, &NotGenerated{gf.mod.Path, FuncKey{gf.fn.QualName, gf.fn.FirstLineNo}, fmt.Errorf("aot: %s.%s: %w", gf.mod.Name, gf.countName(), err)}
		}
		fgs[i] = fg
		for site := range fg.sites {
			gf.sites = append(gf.sites, site)
		}
		sort.Slice(gf.sites, func(i, j int) bool {
			a, b := gf.sites[i], gf.sites[j]
			return a[0] < b[0] || a[0] == b[0] && a[1] < b[1]
		})
	}
	var bodies bytes.Buffer
	for i, fg := range fgs {
		if fg == nil {
			continue // a dropped loop
		}
		fgs[i] = nil
		switch {
		case fg.loop != nil:
			fg.assembleLoop()
		case fg.framed():
			fg.assemble()
		default:
			fg.assembleFast()
		}
		bodies.Write(fg.out.Bytes())
	}
	g.writeSites()
	g.writeNews()
	g.writeFolds()
	src := g.file(bodies.Bytes(), mods)
	bodies = bytes.Buffer{}
	out, err := formatGo(src)
	if err != nil {
		return nil, fmt.Errorf("aot: the generated code does not parse: %v\n%s", err, numbered(src))
	}
	return out, nil
}

// generate generates the code of gf, again where it finds out that it has to
// do without something.
func (g *generator) generate(gf *genFunc) (*funcGen, error) {
	fg := newFuncGen(g, gf)
	for {
		if err := fg.generate(); err != nil {
			return nil, err
		}
		called := fg.tooBig()
		if (!fg.noRoom || fg.keepsNone) && len(called) == 0 {
			return fg, nil
		}
		again := newFuncGen(g, gf)
		again.keepsNone = fg.keepsNone || fg.noRoom
		again.called = maps.Clone(fg.called)
		if again.called == nil {
			again.called = map[int]bool{}
		}
		for _, pc := range called {
			again.called[pc] = true
		}
		fg = again
	}
}

// NotGenerated is the error of Generate about an accepted function for which it
// has no code: a fault of this package, not of the program. The code of others
// can refer to the function, so that the program has to be picked again without
// it (ProgramOptions.Refused).
type NotGenerated struct {
	Path string // of the module
	Key  FuncKey
	Err  error
}

func (e *NotGenerated) Error() string { return e.Err.Error() }
func (e *NotGenerated) Unwrap() error { return e.Err }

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
	opts  GenOptions
	funcs []*genFunc
	// loops are the loops, which have indexes after those of funcs, and codes
	// the code objects that have loops and are no functions of funcs.
	loops, codes []*genFunc
	byFunc       map[*Function]*genFunc
	vars         map[*Function]map[string]bool // varsOf
	useMath      bool
	sites        []*siteGen
	news         []string // the fields of the aotrt.NewSites
	folds        int      // the number of the aotrt.Folds
	smalls       map[*genFunc]*smallFunc
	runSites     map[runKey]*siteGen
	// inPlace are the functions that the generator expressions in place call, and
	// those that these call, with GenOptions.Framed.
	inPlace map[*Function]bool
	// decls are declarations of the package that stand before the functions,
	// and inits lines of init, after the registrations of the functions.
	decls, inits bytes.Buffer
	// globals are the names that frameless code depends on, by their fields,
	// names their declarations and closures those of the closures.
	globals         map[string]*globalVar
	names, closures bytes.Buffer
}

// genFunc is a function of the program.
type genFunc struct {
	mod   *GenModule
	fn    *Function
	id    string
	index int
	hash  [32]byte
	sites [][2]int // the stops of the generated code: instruction and kind, sorted
	// nsites is the number of the aotrt.Sites that the code has.
	nsites int
	fast   bool  // the code is frameless
	loop   *Loop // the loop whose code it is, or nil
	// wide is the code of Loop.Wide, which that of the loop calls where it
	// refuses, and wideOf is the inverse.
	wide, wideOf *genFunc
	// code is the function whose variable of the kind aotrt.Func has the
	// code object: gf itself, or for a loop maybe another one.
	code *genFunc
	// takesFunc says that the frameless function has a parameter fn, the
	// function object (setTakesFunc).
	takesFunc bool
	// statics are the registers whose objects the closure has (Function.statics):
	// in code with a frame those that they got after Python code ran last, and
	// closureHolds.
	statics []map[int32]static
	// needs are the names that the code depends on, and calls the frameless
	// functions that it calls, whose names it needs too.
	needs []*globalVar
	calls []*genFunc
	// asks says that the code asks objects for the functions of their methods,
	// or classes for their __init__, self that it asks super(), and checked that
	// the closure is written.
	asks, self, checked bool
	// loops are the loops of the code object that are compiled on their own.
	loops []*genFunc
}

func (gf *genFunc) funcVar() string {
	if gf.code != nil {
		return gf.code.funcVar()
	}
	return "aotFunc_" + gf.id
}
func (gf *genFunc) entry() string { return "aotEntry_" + gf.id }
func (gf *genFunc) body() string  { return "aotBody_" + gf.id }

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
	if len(g.funcs)+len(g.codes) > 0 || g.opts.Counters || g.opts.ForceStops {
		b.WriteString("import (\n")
		if g.useMath {
			b.WriteString("\t\"math\"\n")
		}
		if g.opts.Counters || g.opts.ForceStops {
			b.WriteString("\t\"sync/atomic\"\n")
		}
		b.WriteString("\n\t\"github.com/i2y/orochi/aotrt\"\n)\n\n")
		// Go refuses an import that nothing uses, as math is when only a loop
		// needs it that dropLoop leaves out.
		b.WriteString("var _ aotrt.Value\n")
		if g.useMath {
			b.WriteString("var _ = math.Pi\n")
		}
		if g.opts.Counters || g.opts.ForceStops {
			b.WriteString("var _ atomic.Bool\n")
		}
		b.WriteString("\n")
	}
	if len(g.funcs)+len(g.codes) > 0 {
		b.WriteString("// The compiled functions, which init registers.\nvar (\n")
		for _, gf := range g.funcs {
			fmt.Fprintf(&b, "\t%s aotrt.Func // %s.%s\n", gf.funcVar(), gf.mod.Name, gf.fn.QualName)
		}
		for _, gf := range g.codes {
			fmt.Fprintf(&b, "\t%s aotrt.Func // the loops of %s.%s\n", gf.funcVar(), gf.mod.Name, gf.fn.QualName)
		}
		b.WriteString(")\n\n")
	}
	b.Write(g.decls.Bytes())
	g.writeClosures(&b)
	b.WriteString("func init() {\n")
	for _, gf := range g.funcs {
		fn := gf.fn
		args := make([]string, len(fn.Params))
		for i, p := range fn.Params {
			args[i] = "aotrt." + layouts[p.Kind].arg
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
		if gf.fast && gf.checked {
			fmt.Fprintf(&b, "\t\tClosure: &%s,\n", gf.closure())
		}
		entry := "Entry: " + gf.entry()
		if g.opts.OnlyLoops {
			entry = "Start: func(*aotrt.Thread, *aotrt.Frame) int { return aotrt.LoopRefused }"
		}
		if !g.opts.OnlyLoops && fn.small() {
			entry += ",\n\t\tSmall: true"
		}
		fmt.Fprintf(&b, "\t\t%s,\n%s\t}\n", entry, g.loopsOf(gf))
		fmt.Fprintf(&b, "\taotrt.Register(&%s)\n", gf.funcVar())
	}
	g.registerCodes(&b)
	b.Write(g.inits.Bytes())
	b.WriteString("}\n\n")
	if g.opts.ForceStops {
		b.WriteString(`// When aotStopEvery is n > 0, the code stops at one of n tests of a stop, as
// if chosen at random, whatever the test says; aotStopTests counts the tests.
var aotStopEvery, aotStopTests atomic.Int64

func aotForced() bool {
	n := uint64(aotStopEvery.Load())
	return n > 0 && uint64(aotStopTests.Add(1))*0x9e3779b97f4a7c15>>32%n == 0
}

// aotInRange tests what the compiler knows of an int (internal/aot/ranges.go).
func aotInRange(x, lo, hi int64) {
	if x < lo || x > hi {
		panic("aot: an int is not in the range that the compiler found")
	}
}

`)
	}
	if g.opts.Counters {
		all := append(slices.Clone(g.funcs), g.loops...)
		n := len(all)
		b.WriteString("// aotCounting turns the counts on and off.\nvar aotCounting = true\n\n")
		fmt.Fprintf(&b, "// aotCounts are the counts of the runs, stops and unwinds of the compiled\n// code of each function, which aotCountNames names.\nvar aotCounts [%d][3]atomic.Int64\n\n", n)
		names := make([]string, n)
		sizes := make([]string, n)
		for i, gf := range all {
			names[i] = strconv.Quote(gf.countName())
			sizes[i] = fmt.Sprintf("make([]atomic.Int64, %d)", len(gf.fn.Code.Instrs))
		}
		fmt.Fprintf(&b, "// aotCountNames are module.qualname of the functions.\nvar aotCountNames = [%d]string{%s}\n\n", n, strings.Join(names, ", "))
		fmt.Fprintf(&b, "// aotStopsAt and aotAftersAt are the counts of the stops of each function\n// by instruction: before it, and after it (a call, which wrote its result,\n// or the pending work of a check of the eval breaker); aotPendingAt are the\n// counts of the pending work that the compiled code did, by instruction.\nvar (\naotStopsAt = [%d][]atomic.Int64{%s}\naotAftersAt = [%d][]atomic.Int64{%s}\naotPendingAt = [%d][]atomic.Int64{%s}\n)\n\n",
			n, strings.Join(sizes, ", "), n, strings.Join(sizes, ", "), n, strings.Join(sizes, ", "))
		fmt.Fprintf(&b, "// aotKinds are the counts of the stops of each function by kind (an\n// internal/aot.StopKind; 0 for the stops that have none).\nvar aotKinds [%d][%d]atomic.Int64\n\n", n, numStopKinds)
		sites := make([]string, n)
		for i, gf := range all {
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

// aotCountEarlier counts a stop before the instruction pc there: the interpreter
// goes on before at, and what follows counts one there.
func aotCountEarlier(i, pc, at int) {
	if aotCounting {
		aotStopsAt[i][pc].Add(1)
		aotStopsAt[i][at].Add(-1)
	}
}

func aotCountAfter(i int, ts *aotrt.Thread, f *aotrt.Frame, pc, at int) aotrt.Value {
	if aotCounting {
		aotCounts[i][1].Add(1)
		aotAftersAt[i][pc].Add(1)
	}
	return aotrt.Continue(ts, f, at)
}

func aotCountRecord(i, pc int, call bool) {
	if aotCounting {
		aotCounts[i][1].Add(1)
		if call {
			aotAftersAt[i][pc].Add(1)
		} else {
			aotStopsAt[i][pc].Add(1)
		}
	}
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
		if len(g.loops) > 0 {
			b.WriteString(loopCounters)
		}
	}
	b.Write(bodies)
	return b.Bytes()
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
	head bytes.Buffer // the code before the first instruction
	body bytes.Buffer // the instructions of the body

	succs  [][]int
	ranges [][]regRange // what is known of the ints that each instruction reads (rangeOf)
	live   [][]uint64   // the live registers before each instruction (liveTemps)
	reach  []bool
	dirty  [][]bool // per instruction: the locals whose variables may differ from the frame
	ways   []int    // per instruction: how many ways lead to it
	plain  []string // per local: the suffix of the kinds whose variable has the name of the local
	moved  bool     // the code of the instruction has the moves to the next one already
	labels map[int]bool
	flags  []bool // per local: it has a bound flag
	// per local: a comprehension clears it, so that the frame can have an old
	// value of it
	cleared []bool
	// names says that the code has a frame and checks its closure
	// (checkNames, ready), callsFast that it calls frameless functions, and
	// compares that one of these makes a comparison that counts the C recursion.
	names, callsFast, compares bool
	// asked says that the instruction has had the closure checked.
	asked bool
	// folding says that the instruction is one of a generator expression in
	// place.
	folding bool
	// waits says that the result of the instruction, waiting, is not assigned
	// yet (resultWaits).
	waits   bool
	waiting waitingResult
	// expects are the registers whose values the code of the instruction that
	// is written has in variables of its own, as numbers (rules_any.go).
	expects   map[int]operand
	expectsAt int // the instruction
	// kept says which registers have a variable for the objects that they get
	// by a name (keepNames).
	kept []bool

	loop *loopGen // for a loop

	// objects is what the code has of the objects in the registers, and
	// objectsAt what it has at the labels (gen_held.go). viewSites are the
	// sites by their keys, but for those of manyMembers, which are too many for
	// one, and keepsAttr says which attributes get a variable.
	objects     heldObjects
	objectsAt   map[int]heldObjects
	viewSites   map[string]*siteGen
	manyMembers map[string]bool
	keepsAttr   map[attrOf]bool
	labelled    map[int]bool             // the labels of objectsAt that have the sites
	firsts      map[int]map[int]heldView // what askedFirst has found
	needs       [][]uint64               // the registers with an object of which the code asks something later (needsView)
	// keepsNone says that no attribute gets a variable, and noRoom that a site
	// had no room for one that has.
	keepsNone, noRoom bool

	// smalls are the functions that the calls have in place, nsmall is the number
	// of these calls, callExits what they leave of their arguments, and inlined
	// is the call that has this code in place, or nil (gen_inline.go).
	smalls    map[int][]*smallFunc
	nsmall    int
	callExits map[int]map[int]heldView
	// The objects that the code need not make (gen_unmade.go): where the registers
	// have them, by the instructions, what is known of each, and those that the
	// variables of made ones name.
	unmadeAt []unmadeIn
	unmades  map[int]*unmade
	unmadeOf map[string]*unmade
	called   map[int]bool // the calls that are not to be in place, since the code would be too big
	costs    map[int]int  // how much bigger the calls in place make it (tooBig)
	inlined  *inlined

	// wides has the last one of the instructions that can go on with an int of
	// two words, by the first one, and wideEnds the register with that int
	// before the last one (gen_wide.go).
	wides    map[int]int
	wideEnds map[int]int32
	// words and wordEnds are the word blocks, by their first and their last
	// instruction (gen_words.go).
	words, wordEnds map[int]*wordBlock
	// joined has the instructions after which another form of them, and of some
	// before, comes back to the code.
	joined map[int]bool

	fieldRuns map[int]*fieldRun // the stores of an __init__ that add attributes in a run (findRuns)
	nruns     int

	vars   map[string]string // declared variables: their Go types
	params map[string]bool
	ntemps map[string]int // the temps of the instruction, by Go type
	stops  map[int]bool   // the states whose stop blocks are used
	// stopHomes are the states for the stops before each instruction (stopsAt).
	stopHomes []int
	reloads   []*reloadBlock  // the blocks that take the locals again (reload)
	nreloads  int             // the instructions that use them
	sites     map[[2]int]bool // the stops by instruction and kind
	tail      bytes.Buffer    // the blocks after the code: stops, after-call and pending
	made      bytes.Buffer    // the objects that a record needs, made before it (record)
	foldVars  map[int]string  // the variables of the generator expressions in place (foldOf)
	restarts  map[int]bool    // those with a stop in them (jumpToStop)
	exits     bytes.Buffer    // the functions of the stops of frameless code (exit)
}

func newFuncGen(g *generator, gf *genFunc) *funcGen {
	co := gf.fn.Code
	nloc := len(co.LocalsPlusNames)
	fg := &funcGen{
		g: g, gf: gf, fn: gf.fn, co: co,
		nloc:   nloc,
		nreg:   nloc + co.NRegs,
		labels: make(map[int]bool),
		vars:   make(map[string]string),
		params: make(map[string]bool),
		ntemps: make(map[string]int),
		stops:  make(map[int]bool),
		sites:  make(map[[2]int]bool),
		joined: make(map[int]bool),
	}
	if gf.loop != nil {
		fg.loop = &loopGen{Loop: gf.loop}
	}
	for pc := range gf.fn.Instrs {
		ti := gf.fn.Instrs[pc]
		if gf.fast || !ti.Reachable {
			continue
		}
		fg.names = fg.names || g.asksNames(ti)
		// The interpreter runs a generator in a call of its loop from C code. The
		// room for it, and for the comparisons there, is tested before.
		fg.compares = fg.compares || gf.fn.folded.inPlace(pc)
		for _, f := range ti.Call.Callees() {
			if g.isFast(f) {
				fg.callsFast = true
				fg.compares = fg.compares || g.compares(g.byFunc[f])
			}
		}
	}
	fg.keepNames()
	return fg
}

// asksNames reports whether code with a frame has its closure checked for the
// instruction ti (checkNames, ready), which generate verifies: where it loads a
// name, calls a frameless function, and for a class or for super(). Not for a
// variable of a module, which need not be there yet: it is looked up where it is
// read.
func (g *generator) asksNames(ti *Instr) bool {
	switch x := ti.info.Data.(type) {
	case *newObject, *classFunc, *foldSite:
		return true
	case *boundMethod:
		if x.super {
			return true
		}
	case *builtinCall:
		// isinstance with a builtin type: the load of its name asks.
		return false
	}
	return ti.Global != nil && ti.Global.Kind != GlobalVar && !ti.Global.interpreted() || ti.Attr != "" || g.callsFast(ti.Call) ||
		ti.Call != nil && ti.Call.Kind == CallBuiltin && ti.Call.Name == "isinstance"
}

// callsFast reports whether call calls a frameless function.
func (g *generator) callsFast(call *Call) bool {
	return slices.ContainsFunc(call.Callees(), g.isFast)
}

// isFast reports whether the function f of the program is frameless.
func (g *generator) isFast(f *Function) bool {
	gf := g.byFunc[f]
	return gf != nil && gf.fast
}

// runsPython reports whether Python code may run in the instruction ti of code
// with a frame before the next one: not what runs in pending work, or where a
// frameless function stopped, after which the code tests what its registers
// hold (namesHold). An instruction that can add a name to the module counts as
// one: only another check of the closure finds the names then.
func (g *generator) runsPython(ti *Instr) bool {
	callees := ti.Call.Callees()
	fast := len(callees) > 0 && !slices.ContainsFunc(callees, func(f *Function) bool { return !g.isFast(f) })
	return ti.info.Class == opGeneric || ti.info.Flushes && !fast || ti.info.NewNames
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

// use is declare for code that reads the variable.
func (fg *funcGen) use(name, typ string) string { return fg.declare(name, typ) }

// temp returns a variable of Go type typ for the values that the code of the
// instruction computes: another one at each call. The next instruction uses
// the same variables again.
func (fg *funcGen) temp(typ string) string {
	n := fg.ntemps[typ]
	fg.ntemps[typ] = n + 1
	letter, ok := map[string]string{"int64": "i", "float64": "f", "bool": "b", "aotrt.Value": "v", "int32": "c", "uint64": "w", "[]aotrt.Value": "l"}[typ]
	if !ok {
		panic("aot: a variable of the Go type " + typ)
	}
	return fg.declare(fmt.Sprintf("x%d%s", n, letter), typ)
}

// scratch returns one of the scratch variables that all instructions share:
// ok, a bool; v and r, Values; xi, xf, xb and xl, an int64, a float64, a
// bool and a Value; callee, a function; st, the status of a call of frameless
// code, room, the calls that may run inside the frame, and checked, that the
// closure held (gen_fast.go).
func (fg *funcGen) scratch(name string) string {
	typ := map[string]string{"ok": "bool", "v": "aotrt.Value", "r": "aotrt.Value", "callee": "*aotrt.Function",
		"xi": "int64", "xf": "float64", "xb": "bool", "xl": "aotrt.Value", "st": "aotrt.Status", "room": "int", "checked": "bool", "which": "uint16", "xv": "aotrt.Value", "state": "int"}[name]
	return fg.use(name, typ)
}

// goType is the Go type of a value of kind k that one variable holds.
func goType(k Kind) string {
	if vars := layouts[k].vars; len(vars) == 1 {
		return vars[0].typ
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
func (fg *funcGen) flagName(r int) string {
	if r >= fg.nloc {
		return fmt.Sprintf("t%dok", r)
	}
	return fg.localName(r) + "ok"
}

// tempName is the variable of temporary r holding a value of kind k, with
// the suffix part for the kinds of several variables (layouts).
func tempName(r int, k Kind, part string) string {
	base := "t" + strconv.Itoa(r)
	if part != "" {
		return base + part
	}
	if vars := layouts[k].vars; len(vars) == 1 {
		return base + vars[0].suffix
	}
	return base + "v"
}

// iterVars returns the variables of the list or tuple iterator in register
// r (a temporary), read: the sequence and the index.
func (fg *funcGen) iterVars(r int, k Kind) (seq, index string) {
	return fg.use(tempName(r, k, "sq"), "aotrt.Value"), fg.use(tempName(r, k, "ix"), "int64")
}

// seqName is the part of the names of the functions of aotrt for a list, a
// tuple (or its iterator) or a str: List, Tuple or Str.
func seqName(k Kind) string {
	switch k {
	case KindTuple, KindTupleIter:
		return "Tuple"
	case KindStr, KindStrIter:
		return "Str"
	case KindBytes, KindBytesIter:
		return "Bytes"
	case KindByteArray:
		return "ByteArray"
	}
	return "List"
}

// box returns the Go expression of the Value of register r before pc, as
// the interpreter holds it in a register: an int or a float inline, True or
// False, None, the object.
func (fg *funcGen) box(pc, r int) string {
	k := fg.kind(pc, r)
	l := &layouts[k]
	if l.box == "" {
		panic(fmt.Sprintf("aot: a box of r%d, %s, at %d", r, k, pc))
	}
	if len(l.vars) == 0 {
		return l.box
	}
	return fmt.Sprintf(l.box, fg.data(pc, r))
}

// unbox writes the test that the Value v (a Go expression) is of type t, a
// stop of kind stop before pc where it is not, and returns the Go expression
// of the value as t is held. Of a container it tests the container alone: its
// items are tested where they are read. Of a type that any object can have
// (Kind.IsAny) it tests nothing.
func (fg *funcGen) unbox(stop StopKind, pc int, t Type, v string) string {
	switch {
	case t.Kind.IsAny():
		return v
	case t.Kind == KindNone:
		fg.stopIf(stop, "!aotrt.IsNone("+v+")", pc)
		return ""
	}
	return fg.unboxInto(stop, pc, t.Kind, v, fg.temp(goType(t.Kind)))
}

func (fg *funcGen) unboxInto(stop StopKind, pc int, k Kind, v, x string) string {
	as := layouts[k].as
	if as == "" {
		panic(fmt.Sprintf("aot: no test of a %s at %d", k, pc))
	}
	fg.line("%s, %s = aotrt.%s(%s)", x, fg.scratch("ok"), as, v)
	fg.stopIf(stop, "!ok", pc)
	return x
}

// regVar returns the variable of the value of register r, whose kind is k
// (a data kind, an object kind), read.
func (fg *funcGen) regVar(r int, k Kind) string {
	if k.isStatic() && !fg.kept[r] {
		panic(fmt.Sprintf("aot: r%d has no variable for %s", r, k))
	}
	return fg.use(fg.regName(r, k), goType(k))
}

// slot returns the slot of register r before instruction pc.
func (fg *funcGen) slot(pc, r int) Slot {
	if x, ok := fg.expects[r]; ok && pc == fg.expectsAt {
		return Slot{Type: x.typ, Binding: Set}
	}
	return *fg.fn.Instrs[pc].In[r]
}

// kind returns the kind of register r before instruction pc.
func (fg *funcGen) kind(pc, r int) Kind { return fg.slot(pc, r).Type.Kind }

// data returns the Go expression of the value of register r before pc, of a kind
// that one variable holds.
func (fg *funcGen) data(pc, r int) string {
	if x, ok := fg.expects[r]; ok && pc == fg.expectsAt {
		return x.expr
	}
	if u := fg.unmadeIn(pc, r); u != nil {
		return fg.unmadeObj(u)
	}
	if k := fg.kind(pc, r); !k.isStatic() {
		return fg.regVar(r, k)
	} else {
		return fg.object(pc, r, k)
	}
}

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
// bool, a container; None is handled by the callers): PyObject_IsTrue's.
func (fg *funcGen) truth(pc, r int) string {
	switch k := fg.kind(pc, r); {
	case k == KindInt || k == KindFloat:
		return fg.data(pc, r) + " != 0"
	case k == KindBool:
		return fg.data(pc, r)
	case isSized(k):
		return fg.lenOf(pc, r) + " != 0"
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
// never returns have no variable. (A kind of several variables is assigned
// variable by variable: partVar.)
func (fg *funcGen) assign(r int, k Kind, expr string) {
	if fg.waits && r == fg.waiting.reg {
		fg.waiting.kind = k
		if len(layouts[k].vars) == 1 {
			fg.waiting.name = fg.temp(goType(k))
			fg.line("%s = %s", fg.waiting.name, expr)
		}
		return
	}
	switch vars := layouts[k].vars; len(vars) {
	case 0:
	case 1:
		if name := fg.regName(r, k); expr != name {
			fg.line("%s = %s", fg.declare(name, goType(k)), expr)
		}
	default:
		panic(fmt.Sprintf("aot: an assignment of %s to r%d", k, r))
	}
	switch {
	case fg.loop != nil:
		if fg.flags[r] {
			fg.line("%s = true", fg.declare(fg.loopFlag(r), "bool"))
		}
	case r < fg.nloc && fg.flags[r]:
		fg.line("%s = true", fg.declare(fg.flagName(r), "bool"))
	}
}

// partVar returns the variable with the suffix part of the value of kind k in
// register r, which the code reads or writes.
func (fg *funcGen) partVar(r int, k Kind, part string) string {
	for _, v := range layouts[k].vars {
		if v.suffix == part {
			if fg.loop != nil {
				return fg.use(fg.loopVar(r, k, part), v.typ)
			}
			return fg.use(tempName(r, k, part), v.typ)
		}
	}
	panic(fmt.Sprintf("aot: a %s has no variable %s", k, part))
}

// regName is the variable of register r of kind k (not a range or an
// iterator, which have several).
func (fg *funcGen) regName(r int, k Kind) string {
	if fg.loop != nil {
		return fg.loopVar(r, k, "")
	}
	if r >= fg.nloc {
		return tempName(r, k, "")
	}
	name := fg.localName(r)
	if vars := layouts[k].vars; len(vars) == 1 && vars[0].suffix != fg.plain[r] {
		return name + "_" + vars[0].suffix
	}
	return name
}

// setReg writes the code that writes register r, whose type before the
// instruction pc is t, from its variables to the frame, or in frameless code
// to the record rec.
func (fg *funcGen) setReg(w *bytes.Buffer, pc, r int, t Type) {
	l := &layouts[t.Kind]
	if l.set == "" {
		panic(fmt.Sprintf("aot: write back r%d of %s", r, t))
	}
	if fg.fn.folded.fills(pc, r) {
		// It has the items that the generator expression has given so far.
		empty := "aotrt.BuildList()"
		if t.Kind == KindSet {
			empty = "aotrt.EmptySet(ts)"
		}
		if fg.framed() {
			fmt.Fprintf(w, "aotrt.SetValue(f, %d, %s)\n", r, empty)
		} else {
			fg.madeValue(w, r, empty)
		}
		return
	}
	vars := func() []string {
		switch len(l.vars) {
		case 0:
			switch t.Kind {
			case KindMethod:
				return []string{fg.typeMethod(t)}
			case KindGenexp:
				return []string{fg.genexp(t)}
			}
			return nil
		case 1:
			if u := fg.unmadeIn(pc, r); u != nil {
				// It is made before. In a loop, the call that makes it can come later in
				// the code.
				if fg.inlined == nil {
					fg.declareUnmade(u)
				}
				if code := u.make(); !bytes.Contains(fg.made.Bytes(), []byte(code)) {
					fg.made.WriteString(code)
				}
				return []string{u.obj}
			}
			return []string{fg.regVar(r, t.Kind)}
		}
		vars := make([]string, len(l.vars))
		for i, v := range l.vars {
			vars[i] = fg.partVar(r, t.Kind, v.suffix)
		}
		return vars
	}
	switch {
	case !fg.framed():
		fg.recordReg(w, pc, r, t, vars)
		return
	case fg.loop != nil:
		fg.setLoopReg(w, r, t)
		return
	}
	if t.Kind.isStatic() {
		vars = func() []string { return []string{fg.object(pc, r, t.Kind)} }
	}
	fmt.Fprintf(w, "%s, %s)\n", l.set, strings.Join(append([]string{strconv.Itoa(r)}, vars()...), ", "))
}

// writeLocals writes the code that writes the locals of dirty, as they are
// before instruction q. The frame has NULL for one that was never bound.
//
// A loop writes all that other code can see: the names and the iterators that
// were there at its entry too.
func (fg *funcGen) writeLocals(w *bytes.Buffer, q int, dirty []bool) {
	if fg.loop != nil {
		fg.loopWrite(w, dirty, fg.loop.held[q], func(r int) Slot { return fg.slot(q, r) }, nil)
		return
	}
	for r := 0; r < fg.nloc; r++ {
		if !fg.framed() && fg.fn.folded.inCell(r) {
			fg.newCell(w, q, r)
			continue
		}
		if !fg.framed() && fg.co.LocalsPlusKinds[r]&coFastCell != 0 {
			fmt.Fprintf(w, "rec.Cell(%d, %s)\n", r, fg.cell(r))
		}
		if !dirty[r] || fg.co.LocalsPlusKinds[r]&(coFastCell|coFastFree) != 0 {
			continue
		}
		t := fg.slot(q, r).Type
		switch fg.slot(q, r).Binding {
		case Set:
			fg.setReg(w, q, r, t)
		case MaybeSet:
			fmt.Fprintf(w, "if %s {\n", fg.use(fg.flagName(r), "bool"))
			fg.setReg(w, q, r, t)
			if fg.cleared[r] && fg.framed() {
				fmt.Fprintf(w, "} else {\naotrt.SetNull(f, %d)\n", r)
			}
			w.WriteString("}\n")
		default:
			if fg.framed() {
				fmt.Fprintf(w, "aotrt.SetNull(f, %d)\n", r)
			}
		}
	}
}

// writeState writes the code that writes the state before instruction q to
// the frame: the locals that may differ from the frame and the live
// temporaries, which are live.
func (fg *funcGen) writeState(w *bytes.Buffer, q int, live []int32) {
	if fg.loop != nil {
		fg.loopState(w, -1, q, live)
		return
	}
	fg.writeLocals(w, q, fg.dirty[q])
	for _, r := range live {
		fg.setTemp(w, q, int(r))
	}
}

// cont is the call that continues the frame in the interpreter at pc.
func (fg *funcGen) cont(pc int) string {
	if fg.loop != nil {
		return fg.leaves("aotLoopStop", pc, pc)
	}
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
	if fg.loop != nil {
		return fg.leaves("aotLoopAfter", pc, at)
	}
	if fg.g.opts.Counters {
		return fmt.Sprintf("aotCountAfter(%d, ts, f, %d, %d)", fg.gf.index, pc, at)
	}
	return fmt.Sprintf("aotrt.Continue(ts, f, %d)", at)
}

// raised returns the code that has the interpreter unwind the frame from the
// instruction pc, which raised. The frame has the locals, and gets the
// temporaries that the handler of the instruction reads.
func (fg *funcGen) raised(pc int) string {
	var w bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveRaised {
		if fg.loop == nil {
			fg.setRegAfter(&w, pc, int(r))
		} else if fg.dirty[pc][r] && fg.loop.temporary(int(r)) { // a name can have a newer value in the dict
			fg.setReg(&w, pc, int(r), fg.slot(pc, int(r)).Type)
		}
	}
	return w.String() + "return " + fg.unwind(pc)
}

// unwind is the call that unwinds the frame from the call at pc.
func (fg *funcGen) unwind(pc int) string {
	if fg.loop != nil {
		if fg.g.opts.Counters {
			return fmt.Sprintf("aotLoopUnwind(%d, f, %d)", fg.gf.index, pc)
		}
		return fmt.Sprintf("aotrt.Raised(f, %d)", pc)
	}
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
// holds, the code jumps to the stop block of q. Frameless code needs no test
// of the room of the C recursion: what enters it has made the test
// (compares).
func (fg *funcGen) stopIf(kind StopKind, cond string, q int) {
	if kind == StopCRecursion && !fg.framed() {
		return
	}
	if fg.g.opts.ForceStops {
		// First, since the operation can be done when cond does not hold.
		cond = "aotForced() || " + cond
	}
	fg.stopWhere(kind, cond, q)
}

// forcedStop writes a stop before the instruction q for the tests alone
// (GenOptions.ForceStops), where something is done before a stopWhere.
func (fg *funcGen) forcedStop(kind StopKind, q int) {
	if fg.g.opts.ForceStops {
		fg.stopWhere(kind, "aotForced()", q)
	}
}

// stopWhere is stopIf for a condition that says that the instruction has done
// something, which the code has taken back, or nothing: no other stop may come
// in its place.
func (fg *funcGen) stopWhere(kind StopKind, cond string, q int) {
	fg.line("if %s {\n%s\n}", cond, fg.jumpToStop(kind, q))
}

// framed reports whether the code that is generated has a frame of the
// interpreter, the variable f. That of a generator expression in place is
// written as if it had none (folding): no instruction of the frame is its, and
// it does what frameless code does.
func (fg *funcGen) framed() bool { return !fg.gf.fast && !fg.folding }

// goTo returns the statement that jumps from the instruction pc to the
// instruction target, which is one of its successors.
func (fg *funcGen) goTo(pc, target int) string {
	return fg.moves(pc, target) + fg.provide(target, fg.objectsAfter(pc, fg.objects)) + fmt.Sprintf("goto L%d", target)
}

// moves returns the statements that run on the way from the instruction pc to
// its successor s: a register that has different types on the ways that lead to
// s holds a Value there (aval.single), so one that is held in another way
// before, or not at all since it is None, is written to the variable of the
// Value.
func (fg *funcGen) moves(pc, s int) string {
	if fg.loop != nil {
		return fg.loopWay(pc, s)
	}
	if fg.ways[s] < 2 {
		return ""
	}
	var b strings.Builder
	info := &fg.fn.Instrs[pc].info
	// What the instruction only proves (opInfo.NextIs) leaves the variable of
	// the Value as it is.
	written := [][]regType{info.Writes, info.Next}
	if target, _ := bytecode.ControlFlow(&fg.co.Instrs[pc]); s == target {
		written = [][]regType{info.Writes, info.Taken}
	}
	live := fg.fn.Instrs[s].Live
	for r, to := range fg.fn.Instrs[s].In {
		if !to.Type.Kind.IsAny() || r >= fg.nloc && !slices.Contains(live, int32(r)) {
			continue
		}
		t := fg.fn.Instrs[pc].In[r].Type
		for _, ws := range written {
			for _, w := range ws {
				if int(w.Reg) == r {
					t = w.Type
				}
			}
		}
		l := &layouts[t.Kind]
		if t.Kind == KindNever || len(l.vars) == 1 && l.vars[0].typ == "aotrt.Value" {
			continue // the same variable, or unbound on this way
		}
		x := l.box
		if len(l.vars) == 1 {
			x = fmt.Sprintf(l.box, fg.regVar(r, t.Kind))
		}
		fmt.Fprintf(&b, "%s = %s\n", fg.declare(fg.regName(r, to.Type.Kind), "aotrt.Value"), x)
	}
	return b.String()
}

// stopNow writes an unconditional stop of kind before instruction q.
func (fg *funcGen) stopNow(kind StopKind, q int) {
	fg.line("%s", fg.jumpToStop(kind, q))
}

// generate generates the function.
func (fg *funcGen) generate() error {
	fn := fg.fn
	if len(fn.Instrs) != len(fg.co.Instrs) || len(fn.Locals) != fg.nloc || len(fn.Params) > fg.nloc {
		return fmt.Errorf("the typed form does not match the code")
	}
	for _, p := range fn.Params {
		if layouts[p.Kind].arg == "" {
			return fmt.Errorf("a parameter of type %s", p)
		}
	}
	for pc := range fn.Instrs {
		if fn.Instrs[pc].Reachable && len(fn.Instrs[pc].In) != fg.nreg {
			return fmt.Errorf("instruction %d has %d slots for %d registers", pc, len(fn.Instrs[pc].In), fg.nreg)
		}
	}
	analyze := fg.analyze
	if fg.loop != nil {
		analyze = fg.analyzeLoop
	}
	if err := analyze(); err != nil {
		return err
	}
	fg.findWide()
	fg.findWords()
	fg.findRanges()
	fg.findRuns()
	fg.findUnmade()
	fg.findObjects()
	for i := range fn.Params {
		fg.params[fg.localName(i)] = true
		if fg.flags[i] {
			fmt.Fprintf(&fg.head, "%s = true\n", fg.declare(fg.flagName(i), "bool"))
		}
	}
	if fg.loop == nil { // the frame of a loop has them
		fg.makeCells()
	}
	// The function's entry: the check of the eval breaker of RESUME, whose
	// work the interpreter does before it steps over the NOP that stands
	// for RESUME (skipInitialNop). A function whose body is on the line of
	// the def has no NOP: its frame goes on with the first instruction.
	// Frameless code does no such work: it is short, or tests the breaker
	// itself.
	if fg.framed() && fg.loop == nil {
		first := 0
		if fg.co.Instrs[0].Op == bytecode.OpNop {
			first = 1
		}
		fg.line("if aotrt.Breaker(ts) {\ngoto p0\n}\nq0:")
		fg.tail.WriteString("p0:\n")
		fg.pendingWork(0, 0, first, "q0", nil)
	}
	if fg.inlined != nil {
		fg.objects = fg.inlined.entry
	}
	done := -1   // the last instruction that has its code already
	before := -1 // the instruction that was written last
	for pc := range fg.co.Instrs {
		if !fg.reach[pc] || pc <= done {
			continue
		}
		if fg.labels[pc] {
			if before < 0 && fg.loop == nil || before >= 0 && slices.Contains(fg.succs[before], pc) && !fg.isJump(before) {
				fg.body.WriteString(fg.provide(pc, fg.objects))
			}
			fg.line("L%d:", pc)
			fg.objects = maps.Clone(fg.atLabel(pc))
		}
		before = pc
		if fg.inlined != nil {
			fg.inlined.at = pc
		}
		clear(fg.ntemps)
		fg.asked, fg.folding = false, fg.inPlace(pc)
		if b := fg.words[pc]; b != nil {
			fg.writeWords(b)
			if b.whole {
				done = b.last
				for ; pc <= done; pc++ {
					fg.objects = fg.objectsAfter(pc, fg.objects)
				}
				before = done
				continue
			}
			clear(fg.ntemps)
		}
		ti := fn.Instrs[pc]
		if fg.loop != nil && ti.info.Class == opLeave {
			fg.emitLeave(pc)
			fg.dropViews()
			continue
		}
		if fg.loop != nil && ti.info.Class == opGeneric && ti.rule == nil {
			if err := fg.emitGeneric(pc); err != nil {
				return fmt.Errorf("instruction %d: %w", pc, err)
			}
			fg.dropViews()
			fg.loopMoves(pc)
			fg.join(pc)
			continue
		}
		if ti.info.Class == opLeave {
			fg.stopNow(StopRaise, pc)
			continue
		}
		if fg.loop == nil && ti.info.Class == opGeneric && ti.rule == nil {
			if err := fg.emitMixed(pc); err != nil {
				return fmt.Errorf("instruction %d: %w", pc, err)
			}
			fg.dropViews()
			fg.body.WriteString(fg.moves(pc, pc+1))
			continue
		}
		if fg.loop != nil {
			fg.leaveGlobals(pc)
		}
		if ti.rule == nil || ti.rule.emit == nil {
			return fmt.Errorf("instruction %d (%s) has no rule", pc, fg.co.Instrs[pc].Op)
		}
		if fg.g.opts.ForceStops {
			fg.checkRanges(pc)
		}
		if err := ti.rule.emit(fg, pc, fg.co.Instrs[pc], ti.info); err != nil {
			return fmt.Errorf("instruction %d (%s): %v", pc, fg.co.Instrs[pc].Op, err)
		}
		if fg.co.Instrs[pc].Op == bytecode.OpMove {
			fg.moveObject(pc, fg.co.Instrs[pc])
		}
		if fg.framed() && fg.g.asksNames(ti) && !fg.asked && !fg.closureChecked(pc) {
			return fmt.Errorf("instruction %d (%s) takes the closure to be checked", pc, fg.co.Instrs[pc].Op)
		}
		if fg.loop == nil && slices.Contains(fg.succs[pc], pc+1) && !fg.moved {
			if m := fg.moves(pc, pc+1); m != "" {
				fg.body.WriteString(m)
			}
		}
		fg.moved = false
		fg.objects = fg.objectsAfter(pc, fg.objects)
		if fg.loop != nil {
			fg.loopMoves(pc)
		}
		fg.join(pc)
	}
	fg.folding = false
	fg.writeReloads()
	// The stop blocks.
	states := make([]int, 0, len(fg.stops))
	for q := range fg.stops {
		states = append(states, q)
	}
	sort.Ints(states)
	for _, q := range states {
		fmt.Fprintf(&fg.tail, "s%d:\n", q)
		if !fg.framed() {
			fg.record(&fg.tail, "Before", fmt.Sprintf("s%d", q), q, fn.Instrs[q].Live, "")
			continue
		}
		fg.writeState(&fg.tail, q, fn.Instrs[q].Live)
		fmt.Fprintf(&fg.tail, "return %s\n", fg.cont(q))
	}
	if fg.framed() {
		fg.moveOut()
	}
	return nil
}

// join writes the label where another form of the instructions up to pc comes
// back.
func (fg *funcGen) join(pc int) {
	if fg.joined[pc] {
		fg.line("e%d:", pc)
	}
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
		ss := fn.successors(pc)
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
	fg.ways = make([]int, n)
	for _, ss := range fg.succs {
		for _, s := range ss {
			fg.ways[s]++
		}
	}
	fg.nameLocals()
	// Bound flags: a local that is maybe set where the code is.
	fg.flags, fg.cleared = make([]bool, fg.nloc), make([]bool, fg.nloc)
	for pc := 0; pc < n; pc++ {
		if !fg.reach[pc] {
			continue
		}
		for r := range fg.nloc {
			if fn.Instrs[pc].In[r].Binding == MaybeSet {
				fg.flags[r] = true
			}
		}
		for _, r := range fn.Instrs[pc].info.MayNull {
			if int(r) < fg.nloc {
				fg.cleared[r] = true
			}
		}
	}
	// Dirty locals: forward, may. Without a frame all of them are.
	fg.dirty = make([][]bool, n)
	if !fg.framed() {
		all := slices.Repeat([]bool{true}, fg.nloc)
		for pc := range fg.dirty {
			fg.dirty[pc] = all
		}
		return nil
	}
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

// nameLocals finds the variable that has the name of a local: the one in which
// the first value of the local is held (a parameter: its argument). Values that
// are held in other ways have variables with their suffix (regName).
func (fg *funcGen) nameLocals() {
	fg.plain = make([]string, fg.nloc)
	name := func(r int, k Kind) {
		if vars := layouts[k].vars; r < fg.nloc && fg.plain[r] == "" && len(vars) == 1 {
			fg.plain[r] = vars[0].suffix
		}
	}
	for r, p := range fg.fn.Params {
		name(r, p.Kind)
	}
	for pc := range fg.fn.Instrs {
		if !fg.reach[pc] {
			continue
		}
		info := &fg.fn.Instrs[pc].info
		for _, ws := range [][]regType{info.Writes, info.Next, info.Taken} {
			for _, w := range ws {
				name(int(w.Reg), w.Type.Kind)
			}
		}
	}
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

// dirtyOut returns the dirty locals after instruction pc on its way to s.
func (fg *funcGen) dirtyOut(pc, s int) []bool {
	info := &fg.fn.Instrs[pc].info
	out := append([]bool(nil), fg.dirty[pc]...)
	quick := fg.fn.quickMixed(pc)
	if info.Flushes && !fg.g.callsFast(fg.fn.Instrs[pc].Call) && !quick {
		// The locals are written before the instruction, and the frame's
		// are the truth after it. (Before a call of a frameless function
		// they are written only when it stops.)
		clear(out)
	}
	if info.Class == opGeneric && fg.fn.Instrs[pc].rule == nil && !quick {
		return out // the frame has the results (emitMixed)
	}
	written := [][]regType{info.Writes}
	if s == pc+1 {
		written = append(written, info.Next)
	}
	if target, _ := bytecode.ControlFlow(&fg.co.Instrs[pc]); s == target {
		written = append(written, info.Taken)
	}
	for _, regs := range written {
		for _, w := range regs {
			if int(w.Reg) < fg.nloc {
				out[w.Reg] = true
			}
		}
	}
	return out
}

// writeEntry writes the comment of the function and the start of its entry,
// which takes the arguments out of their Values, and returns the names of the
// arguments there.
func (fg *funcGen) writeEntry(w *bytes.Buffer) []string {
	gf, fn, co := fg.gf, fg.fn, fg.co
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
		if goType(p.Kind) == "aotrt.Value" {
			fmt.Fprintf(w, "%s := args[%d]\n", name, i)
		} else {
			// The guard of Func.Args holds.
			fmt.Fprintf(w, "%s, _ := aotrt.%s(args[%d])\n", name, layouts[p.Kind].as, i)
		}
	}
	return params
}

// assemble writes the function with a frame: its comment, its entry and its
// body.
func (fg *funcGen) assemble() {
	gf, fn := fg.gf, fg.fn
	w := &fg.out
	if fg.names {
		fg.g.addClosure(gf)
	}
	params := fg.writeEntry(w)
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
	fg.writeCode(w)
	w.Write(fg.exits.Bytes())
}

// writeCode writes the variables, the code of the instructions and the blocks
// after it, and ends the function.
func (fg *funcGen) writeCode(w *bytes.Buffer) {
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
		// Go refuses a variable that is only assigned, and the code that was to
		// read one can have been left out, or find its value in the frame.
		for _, name := range names {
			fmt.Fprintf(w, "_ = %s\n", name)
		}
	}
	fg.viewsLine(w)
	w.Write(fg.head.Bytes())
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

// pendingAfter writes the check that ends the interpreter's call of a
// builtin at pc (_CHECK_PERIODIC): the work is done with the call's result
// written, and the code goes on at the next instruction, at q<pc>.
//
// A result for a local waits in a variable of its own until the work is done
// (resultWaits): the local has its old value for the code that runs.
func (fg *funcGen) pendingAfter(pc int) {
	if fg.waits {
		fg.waits = false
		fg.line("if aotrt.Pending(ts) {\ngoto p%d\n}\nq%d:", pc, pc)
		fmt.Fprintf(&fg.tail, "p%d:\n", pc)
		fg.pendingWork(pc, pc, pc+1, fmt.Sprintf("q%d", pc), &fg.waiting)
		fg.assign(fg.waiting.reg, fg.waiting.kind, fg.waiting.name)
		return
	}
	if fg.loop == nil { // loopMoves comes after the work
		fg.body.WriteString(fg.moves(pc, pc+1))
		fg.moved = true
	}
	fg.line("if aotrt.Pending(ts) {\ngoto p%d\n}\nq%d:", pc, pc)
	fmt.Fprintf(&fg.tail, "p%d:\n", pc)
	fg.pendingWork(pc, pc+1, pc+1, fmt.Sprintf("q%d", pc), nil)
}

// waitingResult is the result of a call that waits for the pending work: the
// local that it is for, its kind, and the variable that has it, if any.
type waitingResult struct {
	reg  int
	kind Kind
	name string
}

// resultWaits has assign keep the result of the call in for pendingAfter, when
// the call writes it to a local.
func (fg *funcGen) resultWaits(in bytecode.Instr) {
	if fg.waits = fg.framed() && in.StoresVariable(fg.nloc); fg.waits {
		fg.waiting = waitingResult{reg: int(in.A), kind: KindNever}
	}
}

// pendingWork writes, at the block p<pc> of the tail, the pending work of
// the check of the eval breaker at instruction pc, which the code has found
// set: the state before instruction state is written, and aotrt.DoPending
// does the work as the interpreter does it at pc. An exception unwinds the
// frame from pc. When the work wrote a local through a frame object's
// f_locals or changed what a name holds that a register got by the name
// (StopPendingLocals), or turned monitoring or a step budget on
// (StopPendingBreaker), the frame continues in the interpreter at the
// instruction next (the block w<pc>). Otherwise the code goes on at the
// label resume, with the values it holds: the work assigns none of the
// code's variables, so that what the Go compiler proves of them in a loop,
// such as the bounds of a counter, holds on, and none of them is used after
// the call of DoPending, so that the code that goes on keeps them where it
// had them. The caller writes the label p<pc>.
//
// result is the result of a call that waits until the work is done, or nil:
// the state is then the one before the call, but without its arguments.
func (fg *funcGen) pendingWork(pc, state, next int, resume string, result *waitingResult) {
	w := &fg.tail
	stop := fmt.Sprintf("w%d", pc)
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountPending(%d, %d)\n", fg.gf.index, pc)
	}
	after := state // what goes on after the work
	if result != nil {
		after = next
	}
	same, live := "", fg.fn.Instrs[after].Live
	if fg.loop == nil {
		fg.writeState(w, state, live)
		fg.writeHeld(w, pc)
	} else {
		same = fg.loopPending(w, pc, state, live, stop)
	}
	same = fg.namesHold(after, live, fg.closureChecked(after), fg.gotoStop(StopPendingLocals, pc, stop)) + same
	held := fg.objectsAfter(pc, fg.objects)
	if state != next && result == nil {
		held = inBoth(held, fg.atLabel(next)) // it jumps there
	}
	same += fg.takeAgain(state, held, func() string { return fg.gotoStop(StopPendingLocals, pc, stop) })
	fmt.Fprintf(w, "switch aotrt.DoPending(ts, f, %d, %d) {\ncase aotrt.PendingRaised:\n%s\ncase aotrt.PendingLocals:\n%s\ncase aotrt.PendingBreaker:\n%s\n}\n%sgoto %s\n",
		pc, fg.nloc, fg.raised(pc), fg.gotoStop(StopPendingLocals, pc, stop), fg.gotoStop(StopPendingBreaker, pc, stop), same, resume)
	fmt.Fprintf(w, "%s:\n", stop)
	if result != nil {
		args := []string{strconv.Itoa(result.reg)}
		if result.name != "" {
			args = append(args, result.name)
		}
		fmt.Fprintf(w, "%s, %s)\n", layouts[result.kind].set, strings.Join(args, ", "))
	}
	fmt.Fprintf(w, "return %s\n", fg.afterAt(pc, next))
}

// A genericOp is an operation that a function of the interpreter does, which
// can run Python code and raise: a call of a function of aotrt/ops.go.
type genericOp struct {
	// Call is the statement of the call. It assigns the results to variables
	// (temp).
	Call string
	// Raised is the Go condition that it raised.
	Raised string
	// Operands are the registers that the function reads in the frame, for
	// those whose comment says so (Call, CallKw, Exec): they are written
	// before the call. The others take their operands as arguments.
	Operands []int32
	// Results are the registers that the instruction writes, and the Go
	// expression of the Value of each, which holds after the call.
	Results []regValue
}

type regValue struct {
	Reg   int
	Value string
}

// generic writes the generic operation op of the instruction pc: what the
// frame has to hold, since the code that runs can look at it (the locals and
// the instruction), the call, the way of an exception, which unwinds the
// frame in the interpreter from pc, and the test that the code may go on
// after it. Where it may not (monitoring or a step budget is on, or other
// code wrote a local of the frame), the results are written to their
// registers and the interpreter goes on after the instruction. After
// generic, emit assigns the results to the registers (assign).
//
// The rule sets Flushes, when generic is called on every path of the
// instruction's code: the frame then has the locals after it.
func (fg *funcGen) generic(pc int, op genericOp) {
	fg.writeLocals(&fg.body, pc, fg.dirty[pc])
	for _, r := range op.Operands {
		fg.setReg(&fg.body, pc, int(r), fg.slot(pc, int(r)).Type)
	}
	fg.line("aotrt.SetPC(f, %d)", pc)
	fg.line("%s", op.Call)
	fg.line("if %s {\n%s\n}", op.Raised, fg.raised(pc))
	fg.line("%sif !aotrt.GoOn(ts, f) {\ngoto g%d\n}", fg.ranPython(), pc)
	fmt.Fprintf(&fg.tail, "g%d:\n", pc)
	for _, r := range fg.liveTemps(pc + 1) {
		if !slices.ContainsFunc(op.Results, func(res regValue) bool { return res.Reg == r }) {
			fg.setRegAfter(&fg.tail, pc, r)
		}
	}
	for _, res := range op.Results {
		fmt.Fprintf(&fg.tail, "aotrt.SetValue(f, %d, %s)\n", res.Reg, res.Value)
	}
	fmt.Fprintf(&fg.tail, "return %s\n", fg.after(pc))
}

// liveTemps returns the temporaries that are live before the instruction pc,
// in increasing order.
func (fg *funcGen) liveTemps(pc int) []int {
	if fg.live == nil {
		fg.live = fg.fn.folded.liveInFrame(fg.co, fg.nloc)
	}
	var out []int
	for r := fg.nloc; pc < len(fg.live) && r < fg.nreg; r++ {
		if fg.live[pc][r/64]&(1<<(uint(r)%64)) != 0 {
			out = append(out, r)
		}
	}
	return out
}

// reloadBlock is code in the tail that takes the locals from the frame again. The
// instructions for which it is the same share it: a large function has as many
// locals as instructions after which other code can have written them.
type reloadBlock struct {
	code  string // with reloadStop for the label where a local that does not fit goes
	backs []int  // the numbers of the labels h where the instructions go on
	stops []string
}

const reloadStop = "RELOAD"

// reload writes the code that takes the locals again after the instruction pc,
// except the registers skip, which it writes itself, where the frame has an
// object through which other code can have written them. It goes to the label
// stop when a local does not fit.
func (fg *funcGen) reload(pc int, skip []int, stop string) {
	code := fg.reloadLocals(pc, skip, reloadStop)
	if code == "" {
		return
	}
	i := slices.IndexFunc(fg.reloads, func(b *reloadBlock) bool { return b.code == code })
	if i < 0 {
		i = len(fg.reloads)
		fg.reloads = append(fg.reloads, &reloadBlock{code: code})
	}
	b := fg.reloads[i]
	b.backs, b.stops = append(b.backs, fg.nreloads), append(b.stops, stop)
	fg.line("if aotrt.HasFrameObject(f) {\n%s = %d\ngoto f%d\n}\nh%d:", fg.use("at", "int"), len(b.backs)-1, i, fg.nreloads)
	fg.nreloads++
}

// writeReloads writes the blocks of reload to the tail.
func (fg *funcGen) writeReloads() {
	w := &fg.tail
	// to writes the jump to the label of the instruction in at.
	to := func(label func(i int) string, n int) {
		fmt.Fprintf(w, "switch at {\n")
		for i := range n - 1 {
			fmt.Fprintf(w, "case %d:\ngoto %s\n", i, label(i))
		}
		fmt.Fprintf(w, "}\ngoto %s\n", label(n-1))
	}
	for i, b := range fg.reloads {
		stop := func(i int) string { return b.stops[i] }
		code := b.code
		if len(b.stops) == 1 {
			code = strings.ReplaceAll(code, reloadStop, stop(0))
		} else {
			code = strings.ReplaceAll(code, reloadStop, fmt.Sprintf("f%ds", i))
		}
		fmt.Fprintf(w, "f%d:\n%s", i, code)
		to(func(i int) string { return fmt.Sprintf("h%d", b.backs[i]) }, len(b.backs))
		if len(b.stops) > 1 {
			fmt.Fprintf(w, "f%ds:\n", i)
			to(stop, len(b.stops))
		}
	}
}

// reloadLocals returns the code that reloads from the frame the locals of
// the state before the call at pc, except the registers skip, the call's
// results, after code that ran during the call may have written them through
// a frame object's f_locals: a local whose value does not have the
// representation of its type, or that is bound where the compiled code has
// it unbound or the other way, stops (StopCallLocals), at the label c.
func (fg *funcGen) reloadLocals(pc int, skip []int, c string) string {
	var reload bytes.Buffer
	for r := 0; r < fg.nloc; r++ {
		if slices.Contains(skip, r) || fg.co.LocalsPlusKinds[r]&(coFastCell|coFastFree) != 0 {
			continue // the code reads what is in a cell each time
		}
		s := fg.slot(pc, r)
		t := s.Type
		switch {
		case s.Binding == Unset:
			fmt.Fprintf(&reload, "if !aotrt.Local(f, %d).IsNULL() {\n%s\n}\n", r, fg.gotoStop(StopCallLocals, pc, c))
		case s.Binding == Set:
			reload.WriteString(fg.reloadLocal(r, t.Kind, fmt.Sprintf("aotrt.Local(f, %d)", r), pc, c))
		default:
			flag := fg.use(fg.flagName(r), "bool")
			fmt.Fprintf(&reload, "%s = aotrt.Local(f, %d)\nif %s.IsNULL() == %s {\n%s\n}\nif %s {\n%s}\n",
				fg.scratch("v"), r, "v", flag, fg.gotoStop(StopCallLocals, pc, c), flag, fg.reloadLocal(r, t.Kind, "v", pc, c))
		}
	}
	return reload.String()
}

// reloadLocal returns the code that takes local r, of kind k, from the
// frame's value v after a call, and goes to the label c when v does not have the
// representation of k.
func (fg *funcGen) reloadLocal(r int, k Kind, v string, pc int, c string) string {
	stop := fg.gotoStop(StopCallLocals, pc, c)
	if k == KindNone {
		return fmt.Sprintf("if !aotrt.IsNone(%s) {\n%s\n}\n", v, stop)
	}
	if k.IsAny() {
		x := fg.regVar(r, k)
		return fmt.Sprintf("if %s = %s; %s.IsNULL() {\n%s\n}\n", x, v, x, stop)
	}
	if k == KindInt {
		// The code goes on with no other int, of which it knows less (ranges.go).
		return fmt.Sprintf("if !aotrt.Is(%s, aotrt.Int(%s)) {\n%s\n}\n", v, fg.regVar(r, k), stop)
	}
	as := layouts[k].as
	if as == "" {
		panic(fmt.Sprintf("aot: a local of %s", k))
	}
	return fmt.Sprintf("if %s, %s = aotrt.%s(%s); !ok {\n%s\n}\n", fg.regVar(r, k), fg.scratch("ok"), as, v, stop)
}
