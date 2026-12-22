package aotrt

import "github.com/i2y/orochi/internal/vm"

// Closures: what frameless code depends on.
//
// Frameless code is made for what some names held when the program was
// compiled: the functions that it calls directly, the builtins and math
// functions that it computes, constants that it holds as Go constants. The
// closure of a function lists the names that it reads and those that the
// frameless functions it calls read, all of them. Whoever enters frameless
// code from code with a frame checks the closure first (Check in an Entry,
// CheckFrame in framed code and loops). Nothing changes while frameless
// code runs. Framed code keeps the result of the check until something ran
// that can run Python code, and then checks again: a check costs about two
// nanoseconds when nothing changed, whatever the number of names (a change
// of a listed name is noticed where it happens). The check of another closure
// ends the result of an earlier one too, because what a name held last is
// what GlobalValue and the frames of a stop use: a frame has one closure, for
// all the frameless code that it calls.
//
// A name that the program assigns at run time (global x) is a GlobalVar:
// any value may be there, the code reads it with GlobalValue each time and
// tests it, and may store into it. All others are GlobalFunc, GlobalInt and
// so on: a check fails when the name holds anything else, and the code reads
// nothing. A check that failed is remembered as one that succeeded, and costs
// the same until something changes.

// GlobalKind says what the name of a Global has to be.
type GlobalKind = vm.AOTGlobalKind

// The kinds of Global, with the fields that each uses besides Kind, Path, Of
// and Name.
const (
	// GlobalFunc: a Python function whose code is that of Func.
	GlobalFunc = vm.AOTGlobalFunc
	// GlobalModule: a module. Other Globals name its attributes (Of).
	GlobalModule = vm.AOTGlobalModule
	// GlobalClass: a class made by a class statement, whose metaclass is
	// type. Other Globals name its attributes, inherited ones included
	// (Of).
	GlobalClass = vm.AOTGlobalClass
	// GlobalBuiltin: the builtin Builtin, which the module's globals do not
	// hide.
	GlobalBuiltin = vm.AOTGlobalBuiltin
	// GlobalMath: the function Math of the math module.
	GlobalMath = vm.AOTGlobalMath
	// GlobalInt, GlobalFloat, GlobalBool (True where Int is not 0),
	// GlobalStr and GlobalNone: that constant, of exactly that type.
	GlobalInt   = vm.AOTGlobalInt
	GlobalFloat = vm.AOTGlobalFloat
	GlobalBool  = vm.AOTGlobalBool
	GlobalStr   = vm.AOTGlobalStr
	GlobalNone  = vm.AOTGlobalNone
	// GlobalVar: a variable that has a value, whatever it is.
	GlobalVar = vm.AOTGlobalVar
	// GlobalConst is no name: it is item Index of co_consts of the code of
	// Func, which gives frameless code the constants that are objects (a
	// str, a tuple, an int past int64). Path and Name are not used.
	GlobalConst = vm.AOTGlobalConst
	// GlobalDefault is the default of the parameter Index of the function
	// that Of names (Default), and GlobalKwDefault the item Name of its
	// __kwdefaults__: any value, for a call that leaves the argument out.
	GlobalDefault   = vm.AOTGlobalDefault
	GlobalKwDefault = vm.AOTGlobalKwDefault
)

// Global is a name that compiled code depends on, and where it is found:
//
//   - with Of nil, a global of the program's file Path (as in Func.Path), or
//     a builtin that these globals do not hide;
//   - with Of not nil, the attribute Name of the module or class that Of
//     names, as the load of Of.Name gives it. A check fails for the
//     data descriptors of type (X.__name__) and for descriptors of a class
//     whose load makes an object or runs code (a classmethod): a function,
//     a staticmethod's function, a property and plain values pass.
//
// The globals of a file are the globals of the function that is checked (or
// of the frame) for Closure.Path, and for another file those of a function
// of that file that the closure names before (a GlobalFunc whose Func.Path
// it is).
//
// A Global is a package variable of the generated code, and may stand in
// many closures: `var aotG_7 = aotrt.Global{...}`.
type Global = vm.AOTGlobal

// Closure is the list of the names that an entry into frameless code depends
// on. Path is the file of the code that enters (the function that Check gets,
// the code of the frame that CheckFrame gets), and Globals its names: one
// that Of or the globals of a file need stands before those that need it.
//
// The function that Check gets is not in Globals, unless some name of the
// closure holds it, as for a recursion.
type Closure = vm.AOTClosure

// RegisterClosure registers k and its Globals. Generated code calls it from
// init functions, after Register of the functions that they name.
func RegisterClosure(k *Closure) { vm.AOTRegisterClosure(k) }

// Check reports whether the names of k hold what the code was made for, for
// a call of the function fn, and lets GlobalValue and Materialize find what
// they hold. It runs no Python code and sets no exception.
func Check(ts *Thread, fn *Function, k *Closure) bool { return vm.AOTCheck(ts, fn, k) }

// CheckFrame is Check for the code that runs in f: framed code and loops.
func CheckFrame(ts *Thread, f *Frame, k *Closure) bool { return vm.AOTCheckFrame(ts, f, k) }

// GlobalValue is what g holds now. Of a GlobalVar it is the variable's value,
// which any code that ran since may have changed: read it again after a
// check. Of the others it is the object that the check found, for
// the code that needs it: the callable of a record, a class, a constant.
//
// It may be called only after a check of a closure that has g succeeded, with
// no Python code since then.
func GlobalValue(ts *Thread, g *Global) Value { return vm.AOTGlobalValue(ts, g) }

// SetGlobalValue stores v in the variable g (a GlobalVar with Of nil), as
// STORE_GLOBAL does, under the condition of GlobalValue.
func SetGlobalValue(ts *Thread, g *Global, v Value) { vm.AOTSetGlobalValue(ts, g, v) }
