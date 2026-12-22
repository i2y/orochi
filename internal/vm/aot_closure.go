package vm

// The names that frameless compiled code depends on. Such code was made for
// what the globals, module attributes and builtins that it and the
// functions it calls read held when the program was compiled: the functions
// it calls directly, the builtins it computes, the constants it has as Go
// constants. No Python code runs while it runs, so they are checked where
// it is entered from code with a frame, all at once (AOTCheck): the closure
// of a compiled function is the list of them.
//
// orochi: none of this is CPython's.

// AOTGlobalKind says what an AOTGlobal has to be.
type AOTGlobalKind uint8

// The kinds of AOTGlobal.
const (
	AOTGlobalFunc      AOTGlobalKind = iota + 1 // a function whose code is bound to Func
	AOTGlobalModule                             // a module (not an instance of a subclass)
	AOTGlobalClass                              // a class made by a class statement, whose metaclass is type
	AOTGlobalBuiltin                            // the builtin Builtin
	AOTGlobalMath                               // the function Math of the math module
	AOTGlobalInt                                // the int Int
	AOTGlobalFloat                              // the float Float, bit for bit
	AOTGlobalBool                               // True where Int is not 0, else False
	AOTGlobalStr                                // the str Str
	AOTGlobalNone                               // None
	AOTGlobalVar                                // any value: a variable
	AOTGlobalConst                              // item Index of co_consts of the code of Func
	AOTGlobalDefault                            // item Index of __defaults__ of the function Of
	AOTGlobalKwDefault                          // the item Name of __kwdefaults__ of the function Of
	aotGlobalKinds
)

// AOTGlobal is a name that frameless code reads; see aotrt.Global.
type AOTGlobal struct {
	Kind    AOTGlobalKind
	Path    string
	Of      *AOTGlobal
	Name    string
	Func    *AOTFunc
	Builtin AOTBuiltin
	Math    AOTMath
	Int     int64
	Float   float64
	Str     string
	Index   int

	slot int // its slot in aotEnv.globals, plus one
}

// AOTClosure is the list of the names that an entry of frameless code
// depends on; see aotrt.Closure.
type AOTClosure struct {
	Path    string
	Globals []*AOTGlobal

	slot int // its slot in aotEnv.closures, plus one
}

// AOTRegisterClosure registers k and its globals.
func AOTRegisterClosure(k *AOTClosure) {
	panic("not yet")
}

// AOTCheck reports whether the names of k hold what the compiled code was
// made for, in the globals of fn; see aotrt.Check.
func AOTCheck(ts *ThreadState, fn *PyFunctionObject, k *AOTClosure) bool {
	panic("not yet")
}

// AOTCheckFrame is AOTCheck for code that runs in frame.
func AOTCheckFrame(ts *ThreadState, frame *AOTFrame, k *AOTClosure) bool {
	panic("not yet")
}

// AOTGlobalValue is the value of g now, after a check of a closure of g.
func AOTGlobalValue(ts *ThreadState, g *AOTGlobal) Value {
	panic("not yet")
}

// AOTSetGlobalValue stores v in the variable g, after a check of a closure
// of g.
func AOTSetGlobalValue(ts *ThreadState, g *AOTGlobal, v Value) {
	panic("not yet")
}
