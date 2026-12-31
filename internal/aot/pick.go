// Package aot is the picker of Hybrid AOT v1: it judges which functions of
// a module can be compiled to Go, and gives each accepted one its typed
// form (typed.go), from which the generator writes the Go code. It works on
// the bytecode that orochi's compiler makes for the module, the code that
// the interpreter runs, and accepts a function only when every instruction
// of it, on the path where no stop condition holds, computes what the
// interpreter computes. Rejections are reported per def (report.go).
package aot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyimports"
)

// The flags of a code object (CPython's CO_*), and of its localsplus.
const (
	coOptimized         = 0x0001
	coGenerator         = 0x0020
	coCoroutine         = 0x0080
	coIterableCoroutine = 0x0100
	coAsyncGenerator    = 0x0200
	coVarargs           = 0x0004
	coVarkeywords       = 0x0008
	coFastHidden        = 0x10
	coFastCell          = 0x40
	coFastFree          = 0x80
	intrinsicImportStar = 2
)

// Pick parses and compiles src, the source of the module file filename,
// as the runtime compiles a module (Py_file_input, compile()'s flags for
// source bytes, mode "exec", the default optimization level 0), and
// judges every def of it. The error is the SyntaxError (or other
// exception) of the parser or the compiler.
func Pick(filename string, src []byte) (*Report, error) {
	m, code, err := pyimports.Compile(filename, src, nil)
	if err != nil {
		return nil, err
	}
	return pick(filename, m, code, func(units []*pickUnit) { acceptMixed(units, false) }), nil
}

// PickEvery is Pick that accepts every function that has compiled code, also
// where the interpreter's own code does so much of it that the interpreter is
// faster. For tests.
func PickEvery(filename string, src []byte) (*Report, error) {
	m, code, err := pyimports.Compile(filename, src, nil)
	if err != nil {
		return nil, err
	}
	return pick(filename, m, code, func(units []*pickUnit) { acceptMixed(units, true) }), nil
}

// defInfo is a def of the module, at any depth.
type defInfo struct {
	name, qualname string
	line           int
	node           ast.Node // *ast.FunctionDef, *ast.AsyncFunctionDef or *ast.Lambda
	where          defCtx
	class          string // the qualname of the class whose body has the def, "" for no method
	sig            []param
	verdict        *Verdict
	cand           *candidate
}

// candidate is a code object of the program: that of a def, or one that no def
// makes (otherCode), whose def then has no node.
type candidate struct {
	unit *pickUnit
	def  *defInfo
	code *bytecode.Code
	// folds are the generator expressions of code that can stand in place of
	// their calls, and folded is the code with those that do (fold.go), nil for
	// none. within says that code is such a one itself, and is not analyzed.
	folds   []*fold
	folded  *foldedCode
	within  bool
	key     string // its name in the types of function values (setKeys), or ""
	storePC int    // the instruction of the module's code that binds the def's name to the function, or -1
	params  []Type // the types of the parameters, in the order of def.sig
	// base are the types that the def gives the parameters, guess those that
	// are guessed, and step says which of them params are (params.go). other
	// are the parameters for which calls in code that compiles have arguments
	// of other types.
	base, guess []Type
	step        guessStep
	other       []bool
	// trial says that the current fixed point is to show whether the code
	// compiles with the types that step has just changed to.
	trial bool
	// open are the parameters whose types the calls in the program give
	// (picker.learn), nil for none. called says that the fixed point has seen
	// a call; settled are those for which it has not found a type, and found
	// those that it found for them later, with which the next one starts
	// (seed).
	open, settled []bool
	found, seed   []Type
	called        bool
	// put are the types of the containers that code hands to the parameters,
	// as far as the function stores into them: nil for nothing.
	put []Type
	// ret is the type of what the code returns, as far as the analysis has
	// come: KindNever when it does not return.
	ret Type
	// handled is the type of what it returns after an exception that it
	// handles, which counts where nothing else is returned: retHandled then.
	handled    Type
	retHandled bool
	// refused is why the structure of the def does not allow a compiled
	// function, and nil when it does.
	refused *rejection
	// byCallee says that the def is rejected for a function that it calls.
	byCallee bool
	res      *result
	// mixed is set for a function that is accepted with instructions that the
	// interpreter's code does (acceptMixed).
	mixed *mixedForm
	fn    *Function

	queued bool
	facts  map[any]bool // what its analyses read (analysis.uses)
	flow   *codeFlow    // that of code, for its analyses
}

// programPick is the whole program whose modules are analyzed together.
type programPick struct {
	files  []*programFile
	byName map[string]*programFile
	units  []*pickUnit
	// attrWrites are the names of the attributes that writesAttr reports.
	attrWrites map[string]bool
}

// pickUnit is one module's parsed input and the picker's work on it.
type pickUnit struct {
	rep   *Report
	mi    *moduleInfo
	defs  []*defInfo
	cands []*candidate
	byKey map[string]*candidate // by candidate.key
	file  *programFile          // nil for a module picked by Pick
}

// funcRef is the resolution of a function object: for a module of a
// program, key is module:qualname; for Pick, it is the qualname.
type funcRef struct {
	key  string
	unit *pickUnit
	def  *defInfo
	cand *candidate
}

// moduleRef is the resolution of a module object of the program.
type moduleRef struct {
	key  string
	file *programFile
	unit *pickUnit
}

// moduleInfo is what the picker knows of the module's bindings.
type moduleInfo struct {
	filename string
	code     *bytecode.Code
	// writes are the instructions of the module's code that bind or
	// delete each global name (StoreName, StoreGlobal, DeleteName,
	// DeleteGlobal).
	writes map[string][]int
	// otherWrites are the global names that other code objects of the
	// module (functions, class bodies, ...) bind or delete with
	// StoreGlobal or DeleteGlobal.
	otherWrites map[string]bool
	starImport  bool
	// mathPC is the instruction of the module's code that binds math by a
	// plain `import math`, or -1.
	mathPC int
	// codes are the code objects in the module's, at any depth.
	codes map[FuncKey][]*bytecode.Code
	// topDefs are the defs by name that bind a global of the module: those
	// at its top level and in its compound statements. byQual are the
	// candidates by qualname.
	topDefs map[string][]*defInfo
	byQual  map[string]*candidate

	// prog, unit and file are the whole-program context. prog is nil for
	// Pick, whose behavior is exactly the one-module picker's.
	prog *programPick
	unit *pickUnit
	file *programFile
	// scope is what the module says of the names of types and classes.
	scope *classScope
	// classes are the classes of the program.
	classes *classTable
	// vars are the variables of the module that its code assigns, as far as
	// an analysis asked for them (variable).
	vars map[string]*variable
	// constants are the numbers of those that constant was asked for, and
	// targets what jumpTargets returns.
	constants map[string]*bytecode.Const
	targets   map[int]bool
	// cells are the variables in cells of the functions of the module, as far
	// as an analysis asked for them (cellVar), and outer is the code object
	// that has each other one among its constants.
	cells map[cellKey]*cellVar
	outer map[*bytecode.Code]*bytecode.Code
	// lambdas are the lambda expressions of the module by their lines.
	lambdas map[int][]*ast.Lambda
	// byCode are the candidates of the module's code objects.
	byCode map[*bytecode.Code]*candidate
	picker *picker
	// imports are the live module-level import bindings by local name.
	imports map[string][]*importBinding
	// funcRefs and moduleRefs are the cross-module resolutions made during
	// inference, by their typed-form keys.
	funcRefs   map[string]*funcRef
	moduleRefs map[string]*moduleRef
}

// pick picks the functions of one module; accept, if any, accepts some of those
// that have no typed form throughout.
func pick(filename string, m *ast.Module, code *bytecode.Code, accept func([]*pickUnit)) *Report {
	units := []*pickUnit{preparePickUnit(filename, m, code, nil, nil)}
	classes := linkClasses(units)
	analyzeLinked(units, classes)
	if accept == nil {
		accept = func([]*pickUnit) {}
	}
	choose(units, classes, accept)
	return units[0].rep
}

// choose makes the typed forms of the functions that compile, after accept has
// accepted some of the others. Where a generator expression calls a function
// that has a frame, it is the interpreter's, and the analyses start again.
func choose(units []*pickUnit, classes *classTable, accept func([]*pickUnit)) {
	for {
		accept(units)
		finishPickUnits(units)
		if !banFramed(units) {
			break
		}
		analyzeAgain(units, classes)
	}
	for _, unit := range units {
		for _, c := range unit.cands {
			c.explain()
		}
	}
}

// preparePickUnit judges the structure of one module's defs. Its candidates
// are analyzed only by analyzePickUnits, after every module of the program
// has been prepared, so that a resolution can point into another module.
func preparePickUnit(filename string, m *ast.Module, code *bytecode.Code, pp *programPick, file *programFile) *pickUnit {
	rep := &Report{Filename: filename, Module: code}
	packageName := ""
	if file != nil {
		packageName = file.packageName()
	}
	mi := scanModule(filename, m, code, packageName)
	unit := &pickUnit{rep: rep, file: file}
	mi.prog = pp
	mi.unit = unit
	mi.file = file
	unit.mi = mi
	if file != nil {
		mi.scope = pp.scopeOf(file)
	} else {
		mi.scope = newClassScope(m, mi.imports, nil, nil)
	}

	var defs []*defInfo
	collectDefs(m.Body, "", ctxTop, &defs)
	mi.topDefs = map[string][]*defInfo{}
	mi.byQual = map[string]*candidate{}
	for _, d := range defs {
		d.verdict = &Verdict{Name: d.name, QualName: d.qualname, Line: d.line, At: d.line}
		rep.Verdicts = append(rep.Verdicts, d.verdict)
		if d.where == ctxTop || d.where == ctxCompound {
			mi.topDefs[d.name] = append(mi.topDefs[d.name], d)
		}
		if c := judgeStructure(mi, d); c != nil {
			c.unit = unit
			d.cand = c
			unit.cands = append(unit.cands, c)
			if mi.byQual[d.qualname] == nil {
				mi.byQual[d.qualname] = c
			} else {
				// Two defs of one name: neither can be a call target
				// (resolve finds the name bound twice), but each is still
				// judged.
				mi.byQual[d.qualname+fmt.Sprintf("@%d", d.line)] = c
			}
		}
	}
	unit.defs = defs
	unit.cands = append(unit.cands, mi.otherCode(unit)...)
	unit.setKeys()
	for _, c := range unit.cands {
		mi.byCode[c.code] = c
		if c.code == code || c.code.Flags&coOptimized != 0 {
			c.folds = findFolds(c.code)
		}
	}
	return unit
}

// judge gives the defs their verdicts, after the analyses.
func judge(units []*pickUnit) {
	for _, unit := range units {
		for _, c := range unit.cands {
			c.res, c.byCallee, c.other = nil, false, nil
			c.mixed, c.fn = nil, nil
		}
	}
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.def.node == nil {
				continue
			}
			v := c.def.verdict
			v.Reason, v.Message, v.At = "", "", c.def.line
			v.Accepted, v.Func = false, nil
			err := c.refused
			if err == nil {
				a := newAnalysis(unit.mi, c)
				a.run()
				c.res = a.check()
				a.release()
				err = c.res.err
			}
			c.reject(err)
		}
	}
	rejectCallers(units)
}

// finishPickUnits makes the typed forms of the accepted defs and links these
// across the whole program.
func finishPickUnits(units []*pickUnit) {
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.def.node == nil || c.def.verdict.Reason != "" {
				c.res = nil
				continue
			}
			c.fn = &Function{
				Name: c.def.name, QualName: c.def.qualname, Filename: unit.rep.Filename,
				FirstLineNo: c.code.FirstLineNo, Code: c.analyzed(), folded: c.folded,
				Params: c.params, Return: c.ret, Locals: c.res.locals,
				Instrs: c.res.instrs, Globals: c.res.globals, Callees: c.res.callees, mod: unit.mi,
			}
			if c.mixed == nil {
				c.fn.plain = c.plainForm(c.fn)
			} else {
				c.fn.Code, c.fn.folded = c.code, c.mixed.folded
				if c.fn.folded != nil {
					c.fn.Code = c.fn.folded.code
				}
			}
			c.def.verdict.Accepted = true
			c.def.verdict.Func = c.fn
			c.def.verdict.At = 0
		}
	}
	var fns []*Function
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.fn != nil {
				c.fn.link()
				if c.fn.plain != nil {
					c.fn.plain.link()
				}
				fns = append(fns, c.fn)
			}
		}
	}
	for _, unit := range units {
		unit.rep.Loops = nil
		for _, c := range unit.cands {
			if len(unit.mi.codes[FuncKey{c.code.QualName, c.code.FirstLineNo}]) > 1 {
				continue // the key does not say which code object it is
			}
			for _, l := range makeLoops(c) {
				l.Func.link()
				if l.Wide != nil {
					l.Wide.Func.link()
				}
				unit.rep.Loops = append(unit.rep.Loops, l)
				if c.fn != nil && l.Worth {
					c.fn.Loops = append(c.fn.Loops, l.Header)
				}
			}
		}
	}
	chooseFrameless(fns)
}

// link sets the typed forms of the functions that f names, which are all made.
func (f *Function) link() {
	for i := range f.Globals {
		g := &f.Globals[i]
		switch g.Kind {
		case GlobalFunc:
			if g.ref != nil && g.ref.cand != nil {
				g.Func = g.ref.cand.fn
			}
		case GlobalModule:
			if len(g.AttrFuncs) != len(g.Attrs) {
				g.AttrFuncs = make([]*Function, len(g.Attrs))
			}
			for i, attr := range g.Attrs {
				if ref := g.attrRefs[attr]; ref != nil && ref.cand != nil {
					g.AttrFuncs[i] = ref.cand.fn
				}
			}
		}
	}
	for pc := range f.Instrs {
		ti := f.Instrs[pc]
		if ti.Global != nil {
			for i := range f.Globals {
				if f.Globals[i].Name == ti.Global.Name {
					ti.Global = &f.Globals[i]
				}
			}
		}
		if ti.Call != nil {
			ti.Call.link()
		}
	}
}

// reject gives the def of c a verdict: err, unless that is nil.
func (c *candidate) reject(err *rejection) {
	if err != nil {
		v := c.def.verdict
		v.Reason, v.Message, v.At = err.reason, err.msg, err.line
	}
}

// rejectCallers rejects the defs that call one that is rejected, and those
// that call these.
func rejectCallers(units []*pickUnit) {
	for changed := true; changed; {
		changed = false
		for _, unit := range units {
			for _, c := range unit.cands {
				if c.def.node == nil || c.res == nil || c.res.construct || c.byCallee {
					continue
				}
				if err := c.rejectedCallee(); err != nil {
					c.reject(err)
					c.byCallee = true
					changed = true
				}
			}
		}
	}
}

// rejectedCallee returns the rejection of c at the first instruction that
// loads a function which is rejected, or nil. When c is rejected itself, that
// counts only before the instruction that is the reason, whose types may
// follow from the call, and not when the function is rejected for what it
// calls.
func (c *candidate) rejectedCallee() *rejection {
	a := newAnalysis(c.unit.mi, c)
	for pc := range c.res.instrs {
		if c.res.err != nil && pc >= c.res.err.pc {
			break
		}
		ti := c.res.instrs[pc]
		var refs []*funcRef // the instruction needs one of them
		switch load := ti.info.Data.(type) {
		case *attrLoad:
			refs = append(refs, load.ref)
		case *classFunc:
			refs = append(refs, load.ref)
		case *boundMethod:
			refs = load.refs
		}
		switch {
		case ti.Global != nil && ti.Global.Kind == GlobalFunc:
			refs = append(refs, ti.Global.ref)
		case ti.Call != nil:
			refs = ti.Call.refs()
		}
		var first *rejection
		for _, ref := range refs {
			var err *rejection
			if ref != nil && (c.res.err == nil || ref.cand == nil || ref.cand != c && !ref.cand.byCallee) {
				err = rejectCallee(a, pc, ref)
			}
			if err == nil {
				first = nil
				break
			}
			if first == nil {
				first = err
			}
		}
		if first != nil {
			return first
		}
	}
	return nil
}

// refs are the functions that the call can call.
func (call *Call) refs() []*funcRef {
	var refs []*funcRef
	if call.ref != nil {
		refs = append(refs, call.ref)
	}
	for i := range call.Others {
		refs = append(refs, call.Others[i].ref)
	}
	return refs
}

// link sets the typed forms of the functions that the call calls, without
// those that are rejected: the interpreter calls these.
func (call *Call) link() {
	if call.ref != nil && call.ref.cand != nil {
		call.Func = call.ref.cand.fn
	}
	if call.Kind != CallMethod {
		return
	}
	var others []Override
	for _, o := range call.Others {
		switch o.Func = o.ref.cand.fn; {
		case o.Func == nil:
		case call.Func == nil:
			call.Name, call.Func, call.Params, call.ref = o.Name, o.Func, o.Params, o.ref
		default:
			others = append(others, o)
		}
	}
	call.Others = others
}

// scanModule finds the bindings of the module's global names in its code
// objects.
func scanModule(filename string, m *ast.Module, code *bytecode.Code, packageName string) *moduleInfo {
	mi := &moduleInfo{
		filename: filename, code: code, writes: map[string][]int{}, otherWrites: map[string]bool{}, mathPC: -1,
		imports: scanImportBindings(m, code, packageName), funcRefs: map[string]*funcRef{}, moduleRefs: map[string]*moduleRef{},
		codes: map[FuncKey][]*bytecode.Code{}, vars: map[string]*variable{}, byCode: map[*bytecode.Code]*candidate{},
		cells: map[cellKey]*cellVar{}, outer: map[*bytecode.Code]*bytecode.Code{}, lambdas: lambdas(m),
	}
	for pc, in := range code.Instrs {
		switch in.Op {
		case bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteName, bytecode.OpDeleteGlobal:
			name := code.Names[in.B]
			mi.writes[name] = append(mi.writes[name], pc)
		case bytecode.OpIntrinsic1:
			if in.C == intrinsicImportStar {
				mi.starImport = true
			}
		}
	}
	var walk func(co *bytecode.Code)
	walk = func(co *bytecode.Code) {
		for _, c := range co.Consts {
			if c.Kind != bytecode.ConstCode || c.Code == nil {
				continue
			}
			key := FuncKey{c.Code.QualName, c.Code.FirstLineNo}
			mi.codes[key] = append(mi.codes[key], c.Code)
			mi.outer[c.Code] = co
			for _, in := range c.Code.Instrs {
				switch in.Op {
				case bytecode.OpStoreGlobal, bytecode.OpDeleteGlobal:
					mi.otherWrites[c.Code.Names[in.B]] = true
				case bytecode.OpIntrinsic1:
					if in.C == intrinsicImportStar {
						mi.starImport = true
					}
				}
			}
			walk(c.Code)
		}
	}
	walk(code)
	// import math: LoadInt or LoadConst 0 (the level), LoadNone or
	// LoadConst None (the fromlist), ImportName math, and the store of its
	// result to math, with no jump into the sequence.
	if ws := mi.writes["math"]; len(ws) == 1 {
		pc := ws[0]
		if pc >= 3 && isPlainImport(code, pc, "math") {
			mi.mathPC = pc
		}
	}
	return mi
}

// isPlainImport reports whether the store at pc binds name to the result
// of `import name` (level 0, no fromlist) made by the three instructions
// before it.
func isPlainImport(co *bytecode.Code, pc int, name string) bool {
	st := co.Instrs[pc]
	if st.Op != bytecode.OpStoreName && st.Op != bytecode.OpStoreGlobal {
		return false
	}
	imp, lvl, from := co.Instrs[pc-1], co.Instrs[pc-3], co.Instrs[pc-2]
	if imp.Op != bytecode.OpImportName || co.Names[imp.B] != name || imp.A != st.A {
		return false
	}
	isZero := (lvl.Op == bytecode.OpLoadInt && lvl.B == 0) ||
		(lvl.Op == bytecode.OpLoadConst && co.Consts[lvl.B].Kind == bytecode.ConstInt && co.Consts[lvl.B].Big == nil && co.Consts[lvl.B].Int == 0)
	isNone := from.Op == bytecode.OpLoadNone ||
		(from.Op == bytecode.OpLoadConst && co.Consts[from.B].Kind == bytecode.ConstNone)
	if !isZero || !isNone || lvl.A != imp.C || from.A != imp.C+1 {
		return false
	}
	// No instruction of the sequence after its first is a jump target.
	for _, in := range co.Instrs {
		for i, kind := range bytecode.OperandKinds[in.Op] {
			if kind != bytecode.OperandJump {
				continue
			}
			t := [3]int32{in.A, in.B, in.C}[i]
			if int(t) > pc-3 && int(t) <= pc {
				return false
			}
		}
	}
	for _, h := range co.Handlers {
		if int(h.Target) > pc-3 && int(h.Target) <= pc {
			return false
		}
	}
	return true
}

type defCtx uint8

const (
	ctxTop      defCtx = iota // the module's body
	ctxCompound               // a compound statement of the module's body
	ctxClass                  // a class body
	ctxFunction               // a function body
)

// collectDefs appends the defs of body, at any depth, in source order.
func collectDefs(body []ast.StmtTy, prefix string, ctx defCtx, out *[]*defInfo) {
	inner := ctx
	if ctx == ctxTop {
		inner = ctxCompound
	}
	for _, s := range body {
		switch s := s.(type) {
		case *ast.FunctionDef:
			*out = append(*out, newDef(s.Name, prefix, s.Lineno, s, ctx))
			collectDefs(s.Body, prefix+s.Name+".<locals>.", ctxFunction, out)
		case *ast.AsyncFunctionDef:
			*out = append(*out, newDef(s.Name, prefix, s.Lineno, s, ctx))
			collectDefs(s.Body, prefix+s.Name+".<locals>.", ctxFunction, out)
		case *ast.ClassDef:
			collectDefs(s.Body, prefix+s.Name+".", ctxClass, out)
		case *ast.If:
			collectDefs(s.Body, prefix, inner, out)
			collectDefs(s.Orelse, prefix, inner, out)
		case *ast.For:
			collectDefs(s.Body, prefix, inner, out)
			collectDefs(s.Orelse, prefix, inner, out)
		case *ast.AsyncFor:
			collectDefs(s.Body, prefix, inner, out)
			collectDefs(s.Orelse, prefix, inner, out)
		case *ast.While:
			collectDefs(s.Body, prefix, inner, out)
			collectDefs(s.Orelse, prefix, inner, out)
		case *ast.With:
			collectDefs(s.Body, prefix, inner, out)
		case *ast.AsyncWith:
			collectDefs(s.Body, prefix, inner, out)
		case *ast.Try:
			collectDefs(s.Body, prefix, inner, out)
			for _, h := range s.Handlers {
				if h, ok := h.(*ast.ExceptHandler); ok {
					collectDefs(h.Body, prefix, inner, out)
				}
			}
			collectDefs(s.Orelse, prefix, inner, out)
			collectDefs(s.Finalbody, prefix, inner, out)
		case *ast.TryStar:
			collectDefs(s.Body, prefix, inner, out)
			for _, h := range s.Handlers {
				if h, ok := h.(*ast.ExceptHandler); ok {
					collectDefs(h.Body, prefix, inner, out)
				}
			}
			collectDefs(s.Orelse, prefix, inner, out)
			collectDefs(s.Finalbody, prefix, inner, out)
		case *ast.Match:
			for _, mc := range s.Cases {
				collectDefs(mc.Body, prefix, inner, out)
			}
		}
	}
}

func newDef(name, prefix string, line int, node ast.StmtTy, ctx defCtx) *defInfo {
	d := &defInfo{name: name, qualname: prefix + name, line: line, node: node, where: ctx}
	if ctx == ctxClass {
		d.class = strings.TrimSuffix(prefix, ".")
	}
	return d
}

// judgeStructure finds the code object of the def and checks its structure.
// It returns the candidate, or nil after setting the rejection in the
// verdict when there is no such object.
func judgeStructure(mi *moduleInfo, d *defInfo) *candidate {
	c := &candidate{def: d, storePC: -1}
	noCode := func(format string, args ...any) *candidate {
		c.reject(&rejection{reason: ReasonNoCode, msg: fmt.Sprintf(format, args...), line: d.line})
		return nil
	}
	codes := mi.codes[FuncKey{d.qualname, d.firstLine()}]
	if len(codes) != 1 {
		return noCode("%d code objects of the def were found", len(codes))
	}
	code := codes[0]
	c.code = code
	c.storePC = mi.storeOf(code)
	args, _ := d.parts()
	d.sig = signature(args)
	nparams := code.ArgCount + code.KwOnlyArgCount
	for _, flag := range []int{coVarargs, coVarkeywords} {
		if code.Flags&flag != 0 {
			nparams++
		}
	}
	if nparams != len(d.sig) || nparams > len(code.LocalsPlusNames) {
		return noCode("the code object has %d parameters, the def %d", nparams, len(d.sig))
	}
	c.params = make([]Type, len(d.sig))
	for i := range c.params {
		c.params[i] = mi.paramType(d, i)
	}
	c.refused = judgeCode(c)
	return c
}

// judgeCode returns why the structure of the code object of c allows no
// compiled function, or nil.
func judgeCode(c *candidate) *rejection {
	d, code := c.def, c.code
	rej := func(reason Reason, line int, format string, args ...any) *rejection {
		return &rejection{reason: reason, msg: fmt.Sprintf(format, args...), pc: -1, line: line}
	}
	switch _, async := d.node.(*ast.AsyncFunctionDef); {
	case async:
		return rej(ReasonAsync, d.line, "async def")
	case d.name == "__annotate__":
		return rej(ReasonReserved, d.line, "the name of the compiler's annotation functions")
	case code.Flags&(coCoroutine|coAsyncGenerator) != 0:
		return rej(ReasonAsync, d.line, "a coroutine")
	case code.Flags&(coGenerator|coIterableCoroutine) != 0:
		return rej(ReasonGenerator, d.line, "a generator (yield in the body)")
	}
	for r, k := range code.LocalsPlusKinds {
		if k&coFastHidden != 0 {
			return rej(ReasonComp, d.line, "the hidden local %s of an inlined comprehension", code.LocalsPlusNames[r])
		}
	}
	if pc, r := cellWrite(code, nil, func(pc int) bool { return swapsCell(code, pc) }); pc >= 0 {
		return rej(ReasonComp, lineAt(code, pc), "the variable %s of a comprehension has the name of one that is in a cell", code.LocalsPlusNames[r])
	}
	return nil
}

// cellWrite returns the first instruction of code that writes a register that
// is for a cell, and the register, or -1. The variable of a comprehension has
// such a register when a variable in a cell has its name: the comprehension
// puts the cell away, gives the register the values of its own variable or
// another cell, and puts the cell back. Only the instructions in inside count,
// unless that is nil, and not those for which but is true.
func cellWrite(code *bytecode.Code, inside []bool, but func(pc int) bool) (pc, r int) {
	if !slices.ContainsFunc(code.LocalsPlusKinds, func(k byte) bool { return k&(coFastCell|coFastFree) != 0 }) {
		return -1, -1
	}
	for pc, in := range code.Instrs {
		if inside != nil && !inside[pc] || but(pc) {
			continue
		}
		_, writes := bytecode.RegEffects(code, in)
		for _, r := range writes {
			if r >= 0 && int(r) < len(code.LocalsPlusKinds) && code.LocalsPlusKinds[r]&(coFastCell|coFastFree) != 0 {
				return pc, int(r)
			}
		}
	}
	return -1, -1
}

// storeOf returns the instruction of the module's code that binds a name to
// the function that the module's code has just made of code, or -1.
func (mi *moduleInfo) storeOf(code *bytecode.Code) int {
	mc := mi.code
	for pc, in := range mc.Instrs {
		if in.Op != bytecode.OpMakeFunction || pc+1 >= len(mc.Instrs) {
			continue
		}
		c := mc.Consts[in.B]
		if c.Kind != bytecode.ConstCode || c.Code != code {
			continue
		}
		st := mc.Instrs[pc+1]
		if (st.Op == bytecode.OpStoreName || st.Op == bytecode.OpStoreGlobal) && st.A == in.A && mc.Names[st.B] == code.Name {
			return pc + 1
		}
		return -1
	}
	return -1
}

// functionKey is the reference by which the typed form names a function:
// module:qualname in a program, the qualname in a module picked by Pick.
func functionKey(file *programFile, qualname string) string {
	if file == nil {
		return qualname
	}
	return file.displayName() + ":" + qualname
}

func (mi *moduleInfo) localFuncRef(d *defInfo) *funcRef {
	ref := &funcRef{key: functionKey(mi.file, d.qualname), unit: mi.unit, def: d, cand: d.cand}
	mi.funcRefs[ref.key] = ref
	return ref
}

func programFuncRef(file *programFile, d *defInfo) *funcRef {
	return &funcRef{key: functionKey(file, d.qualname), unit: file.unit, def: d, cand: d.cand}
}

func (mi *moduleInfo) programModuleRef(local string, file *programFile) (Type, *Global) {
	key := file.displayName()
	mr := &moduleRef{key: key, file: file, unit: file.unit}
	mi.moduleRefs[key] = mr
	return Type{Kind: KindModule, Name: key}, &Global{
		Name: local, Kind: GlobalModule, Module: file.module, moduleRef: mr,
	}
}

// funcRefVerdict is the rejection of the function ref points to, or "" for
// one that is accepted, or not judged yet.
func funcRefVerdict(ref *funcRef) Reason {
	if ref == nil || ref.def == nil || ref.def.verdict == nil {
		return ""
	}
	return ref.def.verdict.Reason
}

func rejectCallee(a *analysis, pc int, ref *funcRef) *rejection {
	reason := funcRefVerdict(ref)
	if reason == "" {
		return nil
	}
	msg := ""
	if ref.def != nil && ref.def.verdict != nil {
		msg = ref.def.verdict.Message
	}
	if msg == "" {
		return a.reject(pc, ReasonCalleeRejected, "calls %s, which is not accepted (%s)", ref.key, reason)
	}
	return a.reject(pc, ReasonCalleeRejected, "calls %s, which is not accepted (%s: %s)", ref.key, reason, msg)
}

type exportState uint8

const (
	exportNone exportState = iota
	exportFunc
	exportAmbiguous
)

// functionExport resolves an attribute of file that may be a function: a
// top-level def of file, or a from-import re-export of one, followed through
// re-exports. Cycles and multiple bindings are ambiguous. A plain import of
// a submodule is not a function re-export: `import P.Q as x` binds a module,
// not whatever function x may name elsewhere.
func (pp *programPick) functionExport(file *programFile, attr string, visiting map[string]bool) (*funcRef, exportState) {
	key := file.path + "\x00" + attr
	if visiting[key] {
		return nil, exportAmbiguous
	}
	visiting[key] = true
	defer delete(visiting, key)

	mi := file.unit.mi
	writes := mi.writes[attr]
	if defs := mi.topDefs[attr]; len(defs) != 0 {
		if len(defs) == 1 && len(writes) == 1 && !mi.otherWrites[attr] {
			d := defs[0]
			// A structurally rejected def is still the binding: callers of it
			// are rejected with callee-rejected, like callers of a def whose
			// instructions are rejected.
			if d.cand == nil || d.cand.storePC == writes[0] {
				return programFuncRef(file, d), exportFunc
			}
		}
		return nil, exportAmbiguous
	}
	bindings := mi.imports[attr]
	if len(bindings) == 0 {
		return nil, exportNone
	}
	if len(bindings) != 1 || len(writes) != 1 || mi.otherWrites[attr] {
		return nil, exportAmbiguous
	}
	b := bindings[0]
	if b.kind != bindAttr {
		return nil, exportNone
	}
	base := pp.byName[b.module]
	if base == nil || base.unit == nil {
		return nil, exportNone
	}
	return pp.functionExport(base, b.attr, visiting)
}

// importResolution is what a module-level import binding refers to.
type importResolution uint8

const (
	// importExternal: the import does not refer to the program (a builtin,
	// frozen, standard-library or missing module). The ordinary rules of
	// math, builtins and variables apply, exactly as in Pick.
	importExternal importResolution = iota
	// importResolved: the import refers to a function or module of the
	// program.
	importResolved
	// importUnresolved: the import is of a module of the program, but the
	// name is not an accepted function or module (a variable, an ambiguous
	// or cyclic re-export, a doubly-bound def, a missing attribute). The
	// binding exists, so the name must not fall through to the rules of an
	// unbound one.
	importUnresolved
)

// resolveImportBinding resolves one live module-level import binding of
// this module.
func (mi *moduleInfo) resolveImportBinding(local string, b *importBinding) (Type, *Global, *funcRef, importResolution) {
	if mi.prog == nil {
		return Type{}, nil, nil, importExternal
	}
	switch b.kind {
	case bindModule:
		file := mi.prog.byName[b.module]
		if file == nil || file.unit == nil {
			return Type{}, nil, nil, importExternal
		}
		t, g := mi.programModuleRef(local, file)
		return t, g, nil, importResolved
	case bindAttr:
		base := mi.prog.byName[b.module]
		inProgram := base != nil && base.unit != nil
		if inProgram {
			ref, state := mi.prog.functionExport(base, b.attr, map[string]bool{})
			if state == exportFunc {
				mi.funcRefs[ref.key] = ref
				return Type{Kind: KindFunc, Name: ref.key}, &Global{Name: local, Kind: GlobalFunc, ref: ref}, ref, importResolved
			}
			if state == exportAmbiguous {
				return Type{}, nil, nil, importUnresolved
			}
		}
		// P.x can be a module of the program whether or not P itself has
		// a file: a namespace package has none.
		if file := mi.prog.byName[b.module+"."+b.attr]; file != nil && file.unit != nil {
			t, g := mi.programModuleRef(local, file)
			return t, g, nil, importResolved
		}
		if inProgram {
			return Type{}, nil, nil, importUnresolved
		}
		return Type{}, nil, nil, importExternal
	}
	return Type{}, nil, nil, importExternal
}

// resolve returns what the global name read by the LoadGlobal at pc
// resolves to.
func (mi *moduleInfo) resolve(a *analysis, pc int, name string) (Type, *Global, *rejection) {
	writes := mi.writes[name]
	if defs := mi.topDefs[name]; len(defs) > 0 {
		if len(writes) != 1 || mi.otherWrites[name] {
			n := len(writes)
			if mi.otherWrites[name] {
				n++
			}
			return Type{}, nil, a.reject(pc, ReasonGlobalRebound, "the global %s is bound %d times in the module", name, n)
		}
		for _, d := range defs {
			if d.cand == nil || d.cand.storePC != writes[0] {
				continue
			}
			ref := mi.localFuncRef(d)
			return Type{Kind: KindFunc, Name: ref.key}, &Global{Name: name, Kind: GlobalFunc, ref: ref}, nil
		}
		d := defs[0]
		if len(d.decorators()) > 0 {
			return Type{}, nil, a.reject(pc, ReasonGlobal, "the global %s is what the decorators of its def return", name)
		}
		ref := mi.localFuncRef(d)
		if rej := rejectCallee(a, pc, ref); rej != nil {
			return Type{}, nil, rej
		}
		return Type{}, nil, a.reject(pc, ReasonGlobalRebound, "the global %s is not bound by its def", name)
	}
	if fn := mi.mathImport(name); fn != "" {
		return Type{Kind: KindMathFunc, Name: fn}, &Global{Name: name, Kind: GlobalMathFunc, Attrs: []string{fn}}, nil
	}
	if mi.importOf(name, "collections") == "deque" {
		return Type{Kind: KindBuiltin, Name: "deque"}, &Global{Name: name, Kind: GlobalBuiltin, Attrs: []string{"deque"}}, nil
	}
	if name != "math" && mi.isMath(name) {
		return Type{Kind: KindMathModule}, &Global{Name: name, Kind: GlobalMath}, nil
	}
	// A live import binding can refer to a function or module of the
	// program. It must be the name's only binding. External imports are not
	// resolved here: they fall through, so that plain `import math` keeps
	// its special rule and unknown imports remain ordinary variables.
	if bindings := mi.imports[name]; len(bindings) != 0 && mi.prog != nil {
		if len(bindings) != 1 || len(writes) != 1 || mi.otherWrites[name] {
			n := len(writes)
			if mi.otherWrites[name] {
				n++
			}
			return Type{}, nil, a.reject(pc, ReasonGlobalRebound, "the global %s is bound %d times in the module", name, n)
		}
		t, g, ref, state := mi.resolveImportBinding(name, bindings[0])
		switch state {
		case importResolved:
			if ref != nil && ref.cand == nil {
				return Type{}, nil, rejectCallee(a, pc, ref)
			}
			return t, g, nil
		case importUnresolved:
			b := bindings[0]
			return Type{}, nil, a.reject(pc, ReasonGlobal, "%s of %s is not an accepted function or a module of the program", b.attr, b.module)
		}
	}
	if name == "math" {
		if len(writes) == 1 && writes[0] == mi.mathPC && !mi.otherWrites[name] {
			return Type{Kind: KindMathModule}, &Global{Name: name, Kind: GlobalMath}, nil
		}
		return Type{}, nil, a.reject(pc, ReasonMathBinding, "math is bound %d times in the module, not once by import math", len(writes)+boolCount(mi.otherWrites[name]))
	}
	if builtinNames[name] {
		if len(writes) > 0 || mi.otherWrites[name] {
			return Type{}, nil, a.reject(pc, ReasonShadowed, "the builtin %s is bound in the module", name)
		}
		if len(mi.writes["__builtins__"]) > 0 || mi.otherWrites["__builtins__"] {
			return Type{}, nil, a.reject(pc, ReasonShadowed, "the module binds __builtins__")
		}
		return Type{Kind: KindBuiltin, Name: name}, &Global{Name: name, Kind: GlobalBuiltin, Attrs: []string{name}}, nil
	}
	if len(writes) > 0 || mi.otherWrites[name] {
		return Type{}, nil, a.reject(pc, ReasonGlobal, "the global %s is a variable of the module, not an accepted function", name)
	}
	if mi.starImport {
		return Type{}, nil, a.reject(pc, ReasonStarImport, "the module has a star import, which may bind %s", name)
	}
	return Type{}, nil, a.reject(pc, ReasonGlobal, "the global %s is not an accepted function, math or a supported builtin", name)
}

// mathImport returns the function of math that `from math import f` binds to
// name, whose only binding it is, or "".
func (mi *moduleInfo) mathImport(name string) string {
	if f := mi.importOf(name, "math"); mathFuncs[f] != nil {
		return f
	}
	return ""
}

// importOf returns the x that `from module import x` binds to name, whose only
// binding it is, or "".
func (mi *moduleInfo) importOf(name, module string) string {
	bs := mi.imports[name]
	if len(bs) != 1 || len(mi.writes[name]) != 1 || mi.otherWrites[name] || bs[0].kind != bindAttr || bs[0].module != module {
		return ""
	}
	return bs[0].attr
}

// isMath reports whether `import math as m` is the only binding of the name m.
func (mi *moduleInfo) isMath(name string) bool {
	bs := mi.imports[name]
	return len(bs) == 1 && len(mi.writes[name]) == 1 && !mi.otherWrites[name] && bs[0].kind == bindModule && bs[0].module == "math"
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}
