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

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// The flags of a code object (CPython's CO_*), and of its localsplus.
const (
	coOptimized          = 0x0001
	coGenerator          = 0x0020
	coCoroutine          = 0x0080
	coIterableCoroutine  = 0x0100
	coAsyncGenerator     = 0x0200
	coVarargs            = 0x0004
	coVarkeywords        = 0x0008
	coFastHidden         = 0x10
	coFastCell           = 0x40
	coFastFree           = 0x80
	makeFunctionNoDefsOK = 0x04 | 0x10 // annotations, __annotate__
	intrinsicImportStar  = 2
)

// Pick parses and compiles src, the source of the module file filename,
// as the runtime compiles a module (Py_file_input, compile()'s flags for
// source bytes, mode "exec", the default optimization level 0), and
// judges every def of it. The error is the SyntaxError (or other
// exception) of the parser or the compiler.
func Pick(filename string, src []byte) (*Report, error) {
	m, code, err := compileModuleSource(filename, src, nil)
	if err != nil {
		return nil, err
	}
	return pick(filename, m, code), nil
}

// defInfo is a def of the module, at any depth.
type defInfo struct {
	name, qualname string
	line           int
	node           ast.StmtTy // *ast.FunctionDef or *ast.AsyncFunctionDef
	where          Reason     // "" for the top level, else ReasonNested, ReasonMethod or ReasonNotTop
	verdict        *Verdict
	cand           *candidate
}

// candidate is a def at the top level of the module whose signature and
// structure the picker accepts: its instructions are analyzed.
type candidate struct {
	def      *defInfo
	code     *bytecode.Code
	storePC  int // the instruction of the module's code that binds the def's name to the function, or -1
	params   []Type
	ret      Type
	rejected bool
	res      *result
	fn       *Function
}

// programPick is the whole program whose modules are analyzed together.
type programPick struct {
	files  []*programFile
	byName map[string]*programFile
	units  []*pickUnit
}

// pickUnit is one module's parsed input and the picker's work on it.
type pickUnit struct {
	rep   *Report
	mi    *moduleInfo
	defs  []*defInfo
	cands []*candidate
	file  *programFile // nil for a module picked by Pick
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
	// topDefs are the defs at the top level of the module by name;
	// byQual the candidates by qualname.
	topDefs map[string][]*defInfo
	byQual  map[string]*candidate

	// prog, unit and file are the whole-program context. prog is nil for
	// Pick, whose behavior is exactly the one-module picker's.
	prog *programPick
	unit *pickUnit
	file *programFile
	// imports are the live module-level import bindings by local name.
	imports map[string][]*importBinding
	// funcRefs and moduleRefs are the cross-module resolutions made during
	// inference, by their typed-form keys.
	funcRefs   map[string]*funcRef
	moduleRefs map[string]*moduleRef
}

func pick(filename string, m *ast.Module, code *bytecode.Code) *Report {
	unit := preparePickUnit(filename, m, code, nil, nil)
	analyzePickUnits([]*pickUnit{unit})
	finishPickUnits([]*pickUnit{unit})
	return unit.rep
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

	var defs []*defInfo
	collectDefs(m.Body, "", ctxTop, &defs)
	mi.topDefs = map[string][]*defInfo{}
	mi.byQual = map[string]*candidate{}
	for _, d := range defs {
		d.verdict = &Verdict{Name: d.name, QualName: d.qualname, Line: d.line, At: d.line}
		rep.Verdicts = append(rep.Verdicts, d.verdict)
		if d.where == "" {
			mi.topDefs[d.name] = append(mi.topDefs[d.name], d)
		}
		if c := judgeStructure(mi, d); c != nil {
			d.cand = c
			unit.cands = append(unit.cands, c)
			if mi.byQual[d.qualname] == nil {
				mi.byQual[d.qualname] = c
			} else {
				// Two top-level defs of one name: neither can be a call
				// target (resolve finds the name bound twice), but each
				// is still judged.
				mi.byQual[d.qualname+fmt.Sprintf("@%d", d.line)] = c
			}
		}
	}
	unit.defs = defs
	return unit
}

// analyzePickUnits runs the fixed point over the call graph of all the
// modules: analyze every candidate with the return types known so far,
// until no return type changes and no candidate is newly rejected. Return
// types only grow (from KindNever to one type) and rejections are final, so
// this ends. A rejection of a callee in one module propagates to its
// callers in the other modules here, at the same fixed point.
func analyzePickUnits(units []*pickUnit) {
	for {
		changed := false
		for _, unit := range units {
			for _, c := range unit.cands {
				if c.rejected {
					continue
				}
				a := &analysis{mod: unit.mi, cand: c, co: c.code}
				res := a.run()
				c.res = res
				if res.err != nil {
					c.rejected = true
					c.def.verdict.Reason = res.err.reason
					c.def.verdict.Message = res.err.msg
					c.def.verdict.At = res.err.line
					changed = true
					continue
				}
				if !res.ret.Equal(c.ret) {
					c.ret = res.ret
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

// finishPickUnits makes the typed forms of every accepted function, then
// links them across the whole program.
func finishPickUnits(units []*pickUnit) {
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.rejected {
				continue
			}
			c.fn = &Function{
				Name: c.def.name, QualName: c.def.qualname, Filename: unit.rep.Filename,
				FirstLineNo: c.code.FirstLineNo, Code: c.code,
				Params: c.params, Return: c.ret, Locals: c.res.locals,
				Instrs: c.res.instrs, Globals: c.res.globals, Callees: c.res.callees,
			}
			c.def.verdict.Accepted = true
			c.def.verdict.Func = c.fn
			c.def.verdict.At = 0
		}
	}
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.fn == nil {
				continue
			}
			f := c.fn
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
				ti := &f.Instrs[pc]
				if ti.Global != nil {
					for i := range f.Globals {
						if f.Globals[i].Name == ti.Global.Name {
							ti.Global = &f.Globals[i]
						}
					}
				}
				if ti.Call != nil && ti.Call.Kind == CallFunc && ti.Call.ref != nil && ti.Call.ref.cand != nil {
					ti.Call.Func = ti.Call.ref.cand.fn
				}
			}
		}
	}
}

// scanModule finds the bindings of the module's global names in its code
// objects.
func scanModule(filename string, m *ast.Module, code *bytecode.Code, packageName string) *moduleInfo {
	mi := &moduleInfo{
		filename: filename, code: code, writes: map[string][]int{}, otherWrites: map[string]bool{}, mathPC: -1,
		imports: scanImportBindings(m, code, packageName), funcRefs: map[string]*funcRef{}, moduleRefs: map[string]*moduleRef{},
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
	d := &defInfo{name: name, qualname: prefix + name, line: line, node: node}
	switch ctx {
	case ctxCompound:
		d.where = ReasonNotTop
	case ctxClass:
		d.where = ReasonMethod
	case ctxFunction:
		d.where = ReasonNested
	}
	return d
}

// judgeStructure checks where the def is, its signature and its code
// object's structure. It returns the candidate, or nil after setting the
// rejection in the verdict.
func judgeStructure(mi *moduleInfo, d *defInfo) *candidate {
	v := d.verdict
	rej := func(reason Reason, line int, format string, args ...any) *candidate {
		v.Reason, v.Message, v.At = reason, fmt.Sprintf(format, args...), line
		return nil
	}
	switch d.where {
	case ReasonNested:
		return rej(ReasonNested, d.line, "a def inside a function")
	case ReasonMethod:
		return rej(ReasonMethod, d.line, "a def inside a class body")
	case ReasonNotTop:
		return rej(ReasonNotTop, d.line, "a def inside a compound statement of the module")
	}
	fd, ok := d.node.(*ast.FunctionDef)
	if !ok {
		return rej(ReasonAsync, d.line, "async def")
	}
	if len(fd.DecoratorList) > 0 {
		return rej(ReasonDecorated, fd.DecoratorList[0].GetLoc().Lineno, "a def with decorators")
	}
	if len(fd.TypeParams) > 0 {
		return rej(ReasonGeneric, d.line, "a def with type parameters")
	}
	if fd.Name == "__annotate__" {
		return rej(ReasonReserved, d.line, "the name of the compiler's annotation functions")
	}
	args := fd.Args
	switch {
	case args.Vararg != nil:
		return rej(ReasonVarargs, args.Vararg.Lineno, "the parameter *%s", args.Vararg.Arg)
	case args.Kwarg != nil:
		return rej(ReasonKwargs, args.Kwarg.Lineno, "the parameter **%s", args.Kwarg.Arg)
	case len(args.Kwonlyargs) > 0:
		return rej(ReasonKwonly, args.Kwonlyargs[0].Lineno, "the keyword-only parameter %s", args.Kwonlyargs[0].Arg)
	case len(args.Defaults) > 0:
		return rej(ReasonDefaults, args.Defaults[0].GetLoc().Lineno, "a parameter with a default")
	}
	for _, kd := range args.KwDefaults {
		if kd != nil {
			return rej(ReasonDefaults, kd.GetLoc().Lineno, "a parameter with a default")
		}
	}
	var params []Type
	for _, p := range append(append([]ast.ArgTy(nil), args.Posonlyargs...), args.Args...) {
		if p.Annotation == nil {
			return rej(ReasonMissingAnnotation, p.Lineno, "the parameter %s has no annotation", p.Arg)
		}
		t, ok := annotationType(p.Annotation)
		if !ok {
			return rej(ReasonAnnotation, p.Annotation.GetLoc().Lineno,
				"the annotation of %s is not one of int, float, bool, str, list[T], tuple[T, ...] and tuple[T, T, ..., T] (one T throughout), with T one of int, float, bool", p.Arg)
		}
		params = append(params, t)
	}
	// The code object: the module's code makes it with a MakeFunction.
	var code *bytecode.Code
	storePC := -1
	found := 0
	mc := mi.code
	for pc, in := range mc.Instrs {
		if in.Op != bytecode.OpMakeFunction {
			continue
		}
		c := mc.Consts[in.B]
		if c.Kind != bytecode.ConstCode || c.Code == nil || c.Code.Name != fd.Name || c.Code.FirstLineNo != fd.Lineno {
			continue
		}
		found++
		code = c.Code
		if in.Flags&^makeFunctionNoDefsOK != 0 {
			return rej(ReasonDefaults, d.line, "the function is made with defaults or a closure (flags %#x)", in.Flags)
		}
		if pc+1 < len(mc.Instrs) {
			st := mc.Instrs[pc+1]
			if (st.Op == bytecode.OpStoreName || st.Op == bytecode.OpStoreGlobal) && st.A == in.A && mc.Names[st.B] == fd.Name {
				storePC = pc + 1
			}
		}
	}
	if found != 1 {
		return rej(ReasonNoCode, d.line, "%d code objects of the def were found", found)
	}
	switch {
	case code.Flags&(coCoroutine|coAsyncGenerator) != 0:
		return rej(ReasonAsync, d.line, "a coroutine")
	case code.Flags&(coGenerator|coIterableCoroutine) != 0:
		return rej(ReasonGenerator, d.line, "a generator (yield in the body)")
	case code.Flags&(coVarargs|coVarkeywords) != 0:
		return rej(ReasonVarargs, d.line, "variable arguments")
	case code.ArgCount != len(params) || code.KwOnlyArgCount != 0:
		return rej(ReasonNoCode, d.line, "the code object has %d arguments, the def %d parameters", code.ArgCount, len(params))
	}
	for r, k := range code.LocalsPlusKinds {
		switch {
		case k&(coFastCell|coFastFree) != 0:
			return rej(ReasonClosure, d.line, "the variable %s is a cell or a free variable (a closure)", code.LocalsPlusNames[r])
		case k&coFastHidden != 0:
			return rej(ReasonComp, d.line, "the hidden local %s of an inlined comprehension", code.LocalsPlusNames[r])
		}
	}
	if len(code.Handlers) > 0 {
		// The construct that made the exception table, for the report: a
		// try or with statement of the body, else an inlined comprehension.
		if reason, line := handlerStmt(fd.Body); reason != "" {
			return rej(reason, line, "a %s statement (the code has an exception table)", reason)
		}
		for pc, in := range code.Instrs {
			switch in.Op {
			case bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd,
				bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate:
				return rej(ReasonComp, int(code.Positions[pc].Line), "a comprehension (the code has an exception table)")
			}
		}
		h := code.Handlers[0]
		line := d.line
		if int(h.Start) < len(code.Positions) {
			line = int(code.Positions[h.Start].Line)
		}
		return rej(ReasonHandlers, line, "the code has an exception table")
	}
	return &candidate{def: d, code: code, storePC: storePC, params: params}
}

// annotationType returns the type of a parameter annotated with e: the
// plain names int, float, bool and str; list[T], tuple[T, ...] and tuple[T,
// T, ..., T] with one T throughout, which is the same type as tuple[T, ...],
// where T is int, float or bool. The annotation only chooses the
// specialization: the entry guards check the arguments' representations
// (an exact list or tuple), and the compiled code checks each item that it
// reads.
func annotationType(e ast.ExprTy) (Type, bool) {
	item := func(e ast.ExprTy) (Type, bool) {
		name, ok := e.(*ast.Name)
		if !ok {
			return Type{}, false
		}
		switch name.Id {
		case "int":
			return TypeInt, true
		case "float":
			return TypeFloat, true
		case "bool":
			return TypeBool, true
		}
		return Type{}, false
	}
	if t, ok := item(e); ok {
		return t, true
	}
	if name, ok := e.(*ast.Name); ok && name.Id == "str" {
		return TypeStr, true
	}
	sub, ok := e.(*ast.Subscript)
	if !ok {
		return Type{}, false
	}
	base, ok := sub.Value.(*ast.Name)
	if !ok {
		return Type{}, false
	}
	switch base.Id {
	case "list":
		t, ok := item(sub.Slice)
		return ListOf(t), ok
	case "tuple":
		if t, ok := item(sub.Slice); ok {
			return TupleOf(t), true
		}
		elts, ok := sub.Slice.(*ast.Tuple)
		if !ok || len(elts.Elts) == 0 {
			return Type{}, false
		}
		t, ok := item(elts.Elts[0])
		if !ok {
			return Type{}, false
		}
		if len(elts.Elts) == 2 {
			if c, isConst := elts.Elts[1].(*ast.Constant); isConst && c.Value == ast.Ellipsis {
				return TupleOf(t), true
			}
		}
		for _, x := range elts.Elts[1:] {
			if xt, ok := item(x); !ok || !xt.Equal(t) {
				return Type{}, false
			}
		}
		return TupleOf(t), true
	}
	return Type{}, false
}

// handlerStmt returns the first try (ReasonTry) or with (ReasonWith)
// statement of body and its line, looking into compound statements but
// not into nested defs and classes, which have code objects of their own.
func handlerStmt(body []ast.StmtTy) (Reason, int) {
	for _, s := range body {
		var inner [][]ast.StmtTy
		switch s := s.(type) {
		case *ast.Try:
			return ReasonTry, s.Lineno
		case *ast.TryStar:
			return ReasonTry, s.Lineno
		case *ast.With:
			return ReasonWith, s.Lineno
		case *ast.AsyncWith:
			return ReasonWith, s.Lineno
		case *ast.If:
			inner = [][]ast.StmtTy{s.Body, s.Orelse}
		case *ast.For:
			inner = [][]ast.StmtTy{s.Body, s.Orelse}
		case *ast.AsyncFor:
			inner = [][]ast.StmtTy{s.Body, s.Orelse}
		case *ast.While:
			inner = [][]ast.StmtTy{s.Body, s.Orelse}
		case *ast.Match:
			for _, mc := range s.Cases {
				inner = append(inner, mc.Body)
			}
		}
		for _, b := range inner {
			if reason, line := handlerStmt(b); reason != "" {
				return reason, line
			}
		}
	}
	return "", 0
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

// funcRefVerdict is the rejection of the function ref points to, when it
// is known. A candidate not yet rejected has no verdict: its analysis is
// still in progress at the fixed point.
func funcRefVerdict(ref *funcRef) Reason {
	if ref == nil || ref.def == nil || ref.def.verdict == nil {
		return ""
	}
	if ref.cand != nil && !ref.cand.rejected {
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
	if mi.starImport {
		return nil, exportAmbiguous
	}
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
	if mi.starImport {
		return Type{}, nil, a.reject(pc, ReasonStarImport, "the module has a star import, which may bind %s", name)
	}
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
			if rej := rejectCallee(a, pc, ref); rej != nil {
				return Type{}, nil, rej
			}
			return Type{Kind: KindFunc, Name: ref.key}, &Global{Name: name, Kind: GlobalFunc, ref: ref}, nil
		}
		d := defs[0]
		ref := mi.localFuncRef(d)
		if rej := rejectCallee(a, pc, ref); rej != nil {
			return Type{}, nil, rej
		}
		return Type{}, nil, a.reject(pc, ReasonGlobalRebound, "the global %s is not bound by its def", name)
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
			if ref != nil {
				if rej := rejectCallee(a, pc, ref); rej != nil {
					return Type{}, nil, rej
				}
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
		return Type{Kind: KindBuiltin, Name: name}, &Global{Name: name, Kind: GlobalBuiltin}, nil
	}
	if len(writes) > 0 || mi.otherWrites[name] {
		return Type{}, nil, a.reject(pc, ReasonGlobal, "the global %s is a variable of the module, not an accepted function", name)
	}
	return Type{}, nil, a.reject(pc, ReasonGlobal, "the global %s is not an accepted function, math or a supported builtin", name)
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}
