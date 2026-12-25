package vm_test

// Tests of the runtime of compiled code (aot.go, package aotrt), with Go
// written by hand as orochi-compile will generate it for the functions of
// aotModuleSource. Each test runs a program twice: with the module in a
// directory aotc, where its code objects are bound to the Go below, and in
// a directory aoti, where they are not, and compares what the two print.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/vm"
)

// aotModuleSource is the test module. The instruction indexes in the Go below
// are those that orochi's compiler makes of it (aotForms).
const aotModuleSource = `import math


def fib(n: int) -> int:
    return n if n < 2 else fib(n - 1) + fib(n - 2)


def floop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += i * 0.5
    return s


def idiv(a: int, b: int) -> int:
    return a // b


def hyp(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y)


def iadd(a: int, b: int) -> int:
    return a + b


def idiv1(a: int, b: int) -> int:
    return idiv(a, b) + 1


def idiv2(a: int, b: int) -> int:
    return idiv1(a, b) * 2


def rec(n: int) -> int:
    return 0 if n <= 0 else rec(n - 1) + 1
`

// aotModulePath is the path of the compiled module inside the program.
const aotModulePath = "aotc/aotmod.py"

// The functions of the test module, for the counts.
const (
	aotFibIdx = iota
	aotFloopIdx
	aotIdivIdx
	aotHypIdx
	aotIaddIdx
	aotIdiv1Idx
	aotIdiv2Idx
	aotRecIdx
	aotNumFuncs
)

var aotNames = [aotNumFuncs]string{"fib", "floop", "idiv", "hyp", "iadd", "idiv1", "idiv2", "rec"}

// aotForm is the code that Go written by hand is for. The Go names an instruction
// by its index, which is checked with ops: the names of all of them in their
// order, some with their index before them. The registers of temporaries it takes
// from the instructions that write or read them (a, b and c): their numbers are
// the affair of the bytecode compiler, those of the locals are fixed.
type aotForm struct {
	ops  string
	code [64]bytecode.Instr
}

func (f *aotForm) a(pc int) int { return int(f.code[pc].A) }
func (f *aotForm) b(pc int) int { return int(f.code[pc].B) }
func (f *aotForm) c(pc int) int { return int(f.code[pc].C) }

// of fills f with the instructions of the function name.
func (f *aotForm) of(t testing.TB, name string, code []bytecode.Instr) {
	t.Helper()
	want := strings.Fields(f.ops)
	same := len(want) == len(code)
	for pc := 0; same && pc < len(code); pc++ {
		op := code[pc].Op.String()
		same = want[pc] == op || want[pc] == strconv.Itoa(pc)+":"+op
	}
	if !same {
		var b strings.Builder
		for pc, in := range code {
			fmt.Fprintf(&b, " %d:%s", pc, in.Op)
		}
		t.Fatalf("the Go of %s is written for other instructions than the compiler makes; look at the indexes in it.\nThe Go:       %s\nThe compiler:%s", name, f.ops, b.String())
	}
	copy(f.code[:], code)
}

var aotForms = [aotNumFuncs]aotForm{
	aotFibIdx: {ops: "Nop LoadInt Lt JumpIfFalse Move Return" +
		" 6:LoadGlobal LoadNull 8:LoadInt Subtract 10:Call 11:LoadGlobal LoadNull 13:LoadInt Subtract 15:Call 16:Add 17:Return"},
	aotFloopIdx: {ops: "Nop LoadConst Move 3:LoadGlobal LoadNull Move 6:Call GetIter" +
		" 8:ForIter Move Move LoadConst Multiply 13:InplaceAdd Move 15:JumpBackward 16:Return"},
	aotIdivIdx:  {ops: "Nop 1:FloorDivide 2:Return"},
	aotHypIdx:   {ops: "Nop 1:LoadGlobal 2:LoadMethod Multiply Multiply 5:Add 6:Call 7:Return"},
	aotIaddIdx:  {ops: "Nop 1:Add 2:Return"},
	aotIdiv1Idx: {ops: "Nop 1:LoadGlobal LoadNull Move Move 5:Call 6:LoadInt Add 8:Return"},
	aotIdiv2Idx: {ops: "Nop 1:LoadGlobal LoadNull Move Move 5:Call 6:LoadInt Multiply 8:Return"},
	aotRecIdx: {ops: "Nop LoadInt Le JumpIfFalse LoadInt Return" +
		" 6:LoadGlobal LoadNull 8:LoadInt Subtract 10:Call 11:LoadInt Add 13:Return"},
}

// The counts of the runs of the compiled code (entries), its stops
// (Continue) and its unwinds after a callee's error (ContinueError), which
// show that the tests ran the compiled code. Generated code has none;
// aotCounting turns them off for the measurements.
var (
	aotCounting = true
	aotEntries  [aotNumFuncs]atomic.Int64
	aotStops    [aotNumFuncs]atomic.Int64
	aotUnwinds  [aotNumFuncs]atomic.Int64
)

func aotEnter(i int) {
	if aotCounting {
		aotEntries[i].Add(1)
	}
}

func aotStop(i int, ts *aotrt.Thread, f *aotrt.Frame, pc int) aotrt.Value {
	if aotCounting {
		aotStops[i].Add(1)
	}
	return aotrt.Continue(ts, f, pc)
}

func aotUnwind(i int, ts *aotrt.Thread, f *aotrt.Frame, pc int) aotrt.Value {
	if aotCounting {
		aotUnwinds[i].Add(1)
	}
	return aotrt.ContinueError(ts, f, pc)
}

// The compiled functions. They are variables without initializers, which
// registerAOT fills, because the code of each refers to its own.
var (
	aotFibFunc   aotrt.Func
	aotFloopFunc aotrt.Func
	aotIdivFunc  aotrt.Func
	aotHypFunc   aotrt.Func
	aotIaddFunc  aotrt.Func
	aotIdiv1Func aotrt.Func
	aotIdiv2Func aotrt.Func
	aotRecFunc   aotrt.Func
)

var aotRegisterOnce sync.Once

// registerAOT registers the compiled functions, with the keys of the code
// objects that orochi's compiler makes of aotModuleSource.
func registerAOT(t testing.TB) {
	aotRegisterOnce.Do(func() {
		codes := vm.AOTTestFunctions(t, aotModuleSource, "aotmod.py")
		ints := func(n int) []aotrt.Arg {
			args := make([]aotrt.Arg, n)
			for i := range args {
				args[i] = aotrt.ArgInt
			}
			return args
		}
		funcs := []struct {
			f     *aotrt.Func
			i     int
			args  []aotrt.Arg
			entry func(*aotrt.Thread, *aotrt.Function, []aotrt.Value) aotrt.Value
		}{
			{&aotFibFunc, aotFibIdx, ints(1), aotFibEntry},
			{&aotFloopFunc, aotFloopIdx, ints(1), aotFloopEntry},
			{&aotIdivFunc, aotIdivIdx, ints(2), aotIdivEntry},
			{&aotHypFunc, aotHypIdx, []aotrt.Arg{aotrt.ArgFloat, aotrt.ArgFloat}, aotHypEntry},
			{&aotIaddFunc, aotIaddIdx, ints(2), aotIaddEntry},
			{&aotIdiv1Func, aotIdiv1Idx, ints(2), aotIdiv1Entry},
			{&aotIdiv2Func, aotIdiv2Idx, ints(2), aotIdiv2Entry},
			{&aotRecFunc, aotRecIdx, ints(1), aotRecEntry},
		}
		for _, fn := range funcs {
			name := aotNames[fn.i]
			code, ok := codes[name]
			if !ok || code.Argcount != len(fn.args) {
				t.Fatalf("the test module has no function %s of %d parameters", name, len(fn.args))
			}
			aotForms[fn.i].of(t, name, code.Code)
			*fn.f = aotrt.Func{
				Path:        aotModulePath,
				Qualname:    name,
				Firstlineno: code.Firstlineno,
				Hash:        code.Hash,
				Args:        fn.args,
				Entry:       fn.entry,
			}
			aotrt.Register(fn.f)
		}
	})
}

// The int operations of the compiled code: the result and whether it is
// the interpreter's (the int fits in an int64), as the generator writes
// them.

func aotAdd(a, b int64) (int64, bool) {
	s := a + b
	return s, (a^s)&(b^s) >= 0
}

func aotSub(a, b int64) (int64, bool) {
	d := a - b
	return d, (a^b)&(a^d) >= 0
}

func aotMul(a, b int64) (int64, bool) {
	ua, ub := uint64(a), uint64(b)
	if a < 0 {
		ua = -ua
	}
	if b < 0 {
		ub = -ub
	}
	hi, lo := bits.Mul64(ua, ub)
	neg := (a < 0) != (b < 0)
	if hi != 0 || lo > 1<<63 || lo == 1<<63 && !neg {
		return 0, false
	}
	if neg {
		return int64(-lo), true
	}
	return int64(lo), true
}

// aotFloorDiv is long_div of two ints held in Values: ok is false for a
// zero divisor and for the quotient past int64.
func aotFloorDiv(a, b int64) (int64, bool) {
	if b == 0 || a == math.MinInt64 && b == -1 {
		return 0, false
	}
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q, true
}

// fib (r0 n; co_names: fib).

func aotFibEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	return aotFib(ts, fn, n)
}

func aotFib(ts *aotrt.Thread, fn *aotrt.Function, n int64) aotrt.Value {
	aotEnter(aotFibIdx)
	in := &aotForms[aotFibIdx]
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, n)
	if n < 2 {
		aotrt.Pop(ts, f, 17)
		return aotrt.Int(n)
	}
	g, ok := aotrt.LoadGlobal(ts, f, 6, 0)
	if !ok {
		return aotStop(aotFibIdx, ts, f, 6)
	}
	aotrt.SetValue(f, in.a(6), g)
	aotrt.SetNull(f, in.a(7))
	a, ok := aotSub(n, 1)
	if !ok {
		return aotStop(aotFibIdx, ts, f, 8)
	}
	aotrt.SetInt(f, in.a(9), a)
	callee := aotrt.Callee(g, &aotFibFunc)
	if callee == nil || !aotrt.CanCall(ts) {
		return aotStop(aotFibIdx, ts, f, 10)
	}
	aotrt.SetPC(f, 10)
	r := aotFib(ts, callee, a)
	x, ok := aotrt.AsInt(r)
	if !ok {
		if r.IsNULL() {
			return aotUnwind(aotFibIdx, ts, f, 10)
		}
		aotrt.SetValue(f, in.a(10), r)
		return aotStop(aotFibIdx, ts, f, 11)
	}
	aotrt.SetInt(f, in.a(10), x)
	if aotrt.Monitoring(ts) {
		return aotStop(aotFibIdx, ts, f, 11)
	}
	g, ok = aotrt.LoadGlobal(ts, f, 11, 0)
	if !ok {
		return aotStop(aotFibIdx, ts, f, 11)
	}
	aotrt.SetValue(f, in.a(11), g)
	aotrt.SetNull(f, in.a(12))
	b, ok := aotSub(n, 2)
	if !ok {
		return aotStop(aotFibIdx, ts, f, 13)
	}
	aotrt.SetInt(f, in.a(14), b)
	callee = aotrt.Callee(g, &aotFibFunc)
	if callee == nil || !aotrt.CanCall(ts) {
		return aotStop(aotFibIdx, ts, f, 15)
	}
	aotrt.SetPC(f, 15)
	r = aotFib(ts, callee, b)
	y, ok := aotrt.AsInt(r)
	if !ok {
		if r.IsNULL() {
			return aotUnwind(aotFibIdx, ts, f, 15)
		}
		aotrt.SetValue(f, in.a(15), r)
		return aotStop(aotFibIdx, ts, f, 16)
	}
	if aotrt.Monitoring(ts) {
		aotrt.SetInt(f, in.a(15), y)
		return aotStop(aotFibIdx, ts, f, 16)
	}
	sum, ok := aotAdd(x, y)
	if !ok {
		aotrt.SetInt(f, in.a(15), y)
		return aotStop(aotFibIdx, ts, f, 16)
	}
	aotrt.Pop(ts, f, 17)
	return aotrt.Int(sum)
}

// floop (r0 n, r1 s, r2 i; co_names: range).

func aotFloopEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	return aotFloop(ts, fn, n)
}

func aotFloop(ts *aotrt.Thread, fn *aotrt.Function, n int64) aotrt.Value {
	aotEnter(aotFloopIdx)
	in := &aotForms[aotFloopIdx]
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, n)
	s := 0.0
	aotrt.SetFloat(f, 1, s)
	g, ok := aotrt.LoadGlobal(ts, f, 3, 0)
	if !ok {
		return aotStop(aotFloopIdx, ts, f, 3)
	}
	if !aotrt.IsRange(g) {
		aotrt.SetValue(f, in.a(3), g)
		aotrt.SetNull(f, in.a(4))
		aotrt.SetInt(f, in.a(5), n)
		return aotStop(aotFloopIdx, ts, f, 6)
	}
	length := max(n, 0)
	var i int64
	for k := int64(0); k < length; k++ {
		i = k
		// An int times a float is the product of the int's double
		// (float_mul, PyLong_AsDouble), written so that Go does not fuse
		// it with the sum.
		p := float64(float64(i) * 0.5)
		t := s + p
		if t != t && s != s && p != p {
			// Two NaNs (see aotHyp).
			aotrt.SetFloat(f, 1, s)
			aotrt.SetInt(f, 2, i)
			aotrt.SetRangeIter(f, in.b(8), k+1, 1, length-k-1)
			aotrt.SetFloat(f, in.b(13), s)
			aotrt.SetFloat(f, in.c(13), p)
			return aotStop(aotFloopIdx, ts, f, 13)
		}
		s = t
		if aotrt.Breaker(ts) {
			aotrt.SetFloat(f, 1, s)
			aotrt.SetInt(f, 2, i)
			aotrt.SetRangeIter(f, in.b(8), k+1, 1, length-k-1)
			return aotStop(aotFloopIdx, ts, f, 15)
		}
	}
	aotrt.SetFloat(f, 1, s)
	if length > 0 {
		aotrt.SetInt(f, 2, i)
	}
	aotrt.Pop(ts, f, 16)
	return aotrt.Float(s)
}

// idiv (r0 a, r1 b).

func aotIdivEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	a, _ := aotrt.AsInt(args[0])
	b, _ := aotrt.AsInt(args[1])
	return aotIdiv(ts, fn, a, b)
}

func aotIdiv(ts *aotrt.Thread, fn *aotrt.Function, a, b int64) aotrt.Value {
	aotEnter(aotIdivIdx)
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, a)
	aotrt.SetInt(f, 1, b)
	q, ok := aotFloorDiv(a, b)
	if !ok {
		return aotStop(aotIdivIdx, ts, f, 1)
	}
	aotrt.Pop(ts, f, 2)
	return aotrt.Int(q)
}

// hyp (r0 x, r1 y; co_names: math, sqrt).

func aotHypEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	x, _ := aotrt.AsFloat(args[0])
	y, _ := aotrt.AsFloat(args[1])
	return aotHyp(ts, fn, x, y)
}

func aotHyp(ts *aotrt.Thread, fn *aotrt.Function, x, y float64) aotrt.Value {
	aotEnter(aotHypIdx)
	in := &aotForms[aotHypIdx]
	f := aotrt.Push(ts, fn)
	aotrt.SetFloat(f, 0, x)
	aotrt.SetFloat(f, 1, y)
	m, ok := aotrt.LoadGlobal(ts, f, 1, 0)
	if !ok {
		return aotStop(aotHypIdx, ts, f, 1)
	}
	aotrt.SetValue(f, in.a(1), m)
	sqrt, ok := aotrt.LoadModuleAttr(ts, f, 2, 1, m)
	if !ok {
		return aotStop(aotHypIdx, ts, f, 2)
	}
	aotrt.SetValue(f, in.a(2), sqrt)
	aotrt.SetNull(f, in.a(2)+1)
	p := float64(x * x)
	q := float64(y * y)
	t := p + q
	if t != t && p != p && q != q {
		// Of two NaNs, a sum is the one that the machine code puts first,
		// which Go chooses for the interpreter's a + b as it likes.
		aotrt.SetFloat(f, in.b(5), p)
		aotrt.SetFloat(f, in.c(5), q)
		return aotStop(aotHypIdx, ts, f, 5)
	}
	aotrt.SetFloat(f, in.a(5), t)
	if !aotrt.IsMath(sqrt, aotrt.MathSqrt) {
		return aotStop(aotHypIdx, ts, f, 6)
	}
	r, ok := aotrt.Sqrt(ts, f, 6, t)
	if !ok {
		return aotStop(aotHypIdx, ts, f, 6)
	}
	// The check that ends the call of a builtin.
	if aotrt.Pending(ts) {
		aotrt.SetFloat(f, in.a(6), r)
		if aotrt.DoPending(ts, f, 6, 2) == aotrt.PendingRaised {
			return aotUnwind(aotHypIdx, ts, f, 6)
		}
		return aotStop(aotHypIdx, ts, f, 7)
	}
	aotrt.Pop(ts, f, 7)
	return aotrt.Float(r)
}

// iadd (r0 a, r1 b).

func aotIaddEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	a, _ := aotrt.AsInt(args[0])
	b, _ := aotrt.AsInt(args[1])
	return aotIadd(ts, fn, a, b)
}

func aotIadd(ts *aotrt.Thread, fn *aotrt.Function, a, b int64) aotrt.Value {
	aotEnter(aotIaddIdx)
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, a)
	aotrt.SetInt(f, 1, b)
	sum, ok := aotAdd(a, b)
	if !ok {
		return aotStop(aotIaddIdx, ts, f, 1)
	}
	aotrt.Pop(ts, f, 2)
	return aotrt.Int(sum)
}

// idiv1 (r0 a, r1 b; co_names: idiv), and idiv2 (co_names: idiv1).

func aotIdiv1Entry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	a, _ := aotrt.AsInt(args[0])
	b, _ := aotrt.AsInt(args[1])
	return aotIdiv1(ts, fn, a, b)
}

func aotIdiv1(ts *aotrt.Thread, fn *aotrt.Function, a, b int64) aotrt.Value {
	aotEnter(aotIdiv1Idx)
	in := &aotForms[aotIdiv1Idx]
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, a)
	aotrt.SetInt(f, 1, b)
	g, ok := aotrt.LoadGlobal(ts, f, 1, 0)
	if !ok {
		return aotStop(aotIdiv1Idx, ts, f, 1)
	}
	aotrt.SetValue(f, in.a(1), g)
	aotrt.SetNull(f, in.a(2))
	aotrt.SetInt(f, in.a(3), a)
	aotrt.SetInt(f, in.a(4), b)
	callee := aotrt.Callee(g, &aotIdivFunc)
	if callee == nil || !aotrt.CanCall(ts) {
		return aotStop(aotIdiv1Idx, ts, f, 5)
	}
	aotrt.SetPC(f, 5)
	r := aotIdiv(ts, callee, a, b)
	x, ok := aotrt.AsInt(r)
	if !ok {
		if r.IsNULL() {
			return aotUnwind(aotIdiv1Idx, ts, f, 5)
		}
		aotrt.SetValue(f, in.a(5), r)
		return aotStop(aotIdiv1Idx, ts, f, 6)
	}
	if aotrt.Monitoring(ts) {
		aotrt.SetInt(f, in.a(5), x)
		return aotStop(aotIdiv1Idx, ts, f, 6)
	}
	sum, ok := aotAdd(x, 1)
	if !ok {
		aotrt.SetInt(f, in.a(5), x)
		return aotStop(aotIdiv1Idx, ts, f, 6)
	}
	aotrt.Pop(ts, f, 8)
	return aotrt.Int(sum)
}

func aotIdiv2Entry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	a, _ := aotrt.AsInt(args[0])
	b, _ := aotrt.AsInt(args[1])
	return aotIdiv2(ts, fn, a, b)
}

func aotIdiv2(ts *aotrt.Thread, fn *aotrt.Function, a, b int64) aotrt.Value {
	aotEnter(aotIdiv2Idx)
	in := &aotForms[aotIdiv2Idx]
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, a)
	aotrt.SetInt(f, 1, b)
	g, ok := aotrt.LoadGlobal(ts, f, 1, 0)
	if !ok {
		return aotStop(aotIdiv2Idx, ts, f, 1)
	}
	aotrt.SetValue(f, in.a(1), g)
	aotrt.SetNull(f, in.a(2))
	aotrt.SetInt(f, in.a(3), a)
	aotrt.SetInt(f, in.a(4), b)
	callee := aotrt.Callee(g, &aotIdiv1Func)
	if callee == nil || !aotrt.CanCall(ts) {
		return aotStop(aotIdiv2Idx, ts, f, 5)
	}
	aotrt.SetPC(f, 5)
	r := aotIdiv1(ts, callee, a, b)
	x, ok := aotrt.AsInt(r)
	if !ok {
		if r.IsNULL() {
			return aotUnwind(aotIdiv2Idx, ts, f, 5)
		}
		aotrt.SetValue(f, in.a(5), r)
		return aotStop(aotIdiv2Idx, ts, f, 6)
	}
	if aotrt.Monitoring(ts) {
		aotrt.SetInt(f, in.a(5), x)
		return aotStop(aotIdiv2Idx, ts, f, 6)
	}
	product, ok := aotMul(x, 2)
	if !ok {
		aotrt.SetInt(f, in.a(5), x)
		return aotStop(aotIdiv2Idx, ts, f, 6)
	}
	aotrt.Pop(ts, f, 8)
	return aotrt.Int(product)
}

// rec (r0 n; co_names: rec).

func aotRecEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	return aotRec(ts, fn, n)
}

func aotRec(ts *aotrt.Thread, fn *aotrt.Function, n int64) aotrt.Value {
	aotEnter(aotRecIdx)
	in := &aotForms[aotRecIdx]
	f := aotrt.Push(ts, fn)
	aotrt.SetInt(f, 0, n)
	if n <= 0 {
		aotrt.Pop(ts, f, 13)
		return aotrt.Int(0)
	}
	g, ok := aotrt.LoadGlobal(ts, f, 6, 0)
	if !ok {
		return aotStop(aotRecIdx, ts, f, 6)
	}
	aotrt.SetValue(f, in.a(6), g)
	aotrt.SetNull(f, in.a(7))
	a, ok := aotSub(n, 1)
	if !ok {
		return aotStop(aotRecIdx, ts, f, 8)
	}
	aotrt.SetInt(f, in.a(9), a)
	callee := aotrt.Callee(g, &aotRecFunc)
	if callee == nil || !aotrt.CanCall(ts) {
		return aotStop(aotRecIdx, ts, f, 10)
	}
	aotrt.SetPC(f, 10)
	r := aotRec(ts, callee, a)
	x, ok := aotrt.AsInt(r)
	if !ok {
		if r.IsNULL() {
			return aotUnwind(aotRecIdx, ts, f, 10)
		}
		aotrt.SetValue(f, in.a(10), r)
		return aotStop(aotRecIdx, ts, f, 11)
	}
	if aotrt.Monitoring(ts) {
		aotrt.SetInt(f, in.a(10), x)
		return aotStop(aotRecIdx, ts, f, 11)
	}
	sum, ok := aotAdd(x, 1)
	if !ok {
		aotrt.SetInt(f, in.a(10), x)
		return aotStop(aotRecIdx, ts, f, 11)
	}
	aotrt.Pop(ts, f, 13)
	return aotrt.Int(sum)
}

// The runs of the tests.

// aotCounts are the counts of a run.
type aotCounts struct {
	entries, stops, unwinds [aotNumFuncs]int64
}

func aotResetCounts() {
	for i := range aotNumFuncs {
		aotEntries[i].Store(0)
		aotStops[i].Store(0)
		aotUnwinds[i].Store(0)
	}
}

func aotSnapshot() aotCounts {
	var c aotCounts
	for i := range aotNumFuncs {
		c.entries[i] = aotEntries[i].Load()
		c.stops[i] = aotStops[i].Load()
		c.unwinds[i] = aotUnwinds[i].Load()
	}
	return c
}

func (c aotCounts) String() string {
	var b strings.Builder
	for i := range aotNumFuncs {
		fmt.Fprintf(&b, "%s: %d entries, %d stops, %d unwinds; ", aotNames[i], c.entries[i], c.stops[i], c.unwinds[i])
	}
	return b.String()
}

// aotDirs writes the test module to the directory compiled, whose path ends
// in aotModulePath's directory, so that its code objects are bound, and to
// interpreted, where they are not.
func aotDirs(t testing.TB) (compiled, interpreted string) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"aotc", "aoti"} {
		dir := filepath.Join(root, d)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "aotmod.py"), []byte(aotModuleSource), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, "aotc"), filepath.Join(root, "aoti")
}

// aotRun runs prog in-process, as a program's main module, after the import
// of the test module from dir, and returns its standard output, its
// standard error and its exit status, with dir written <dir>.
func aotRun(dir, prog string) string {
	src := "import sys\nsys.path.insert(0, " + strconv.Quote(dir) + ")\nimport aotmod\n" + prog
	stdout, stderr, status := vm.RunOrochi(src)
	out := stdout + "-- stderr\n" + stderr + "-- exit status " + strconv.Itoa(status) + "\n"
	return strings.ReplaceAll(out, dir, "<dir>")
}

// aotCompare runs prog with the interpreted module and with the compiled
// one, fails the test when the two print anything different or when
// compiled code ran for the interpreted module, and returns the output and
// the counts of the compiled run.
func aotCompare(t *testing.T, prog string) (string, aotCounts) {
	t.Helper()
	prog = vm.WithoutImportCallbacks(prog)
	registerAOT(t)
	compiled, interpreted := aotDirs(t)
	aotResetCounts()
	want := aotRun(interpreted, prog)
	if c := aotSnapshot(); c != (aotCounts{}) {
		t.Errorf("compiled code ran for the interpreted module: %v", c)
	}
	aotResetCounts()
	got := aotRun(compiled, prog)
	counts := aotSnapshot()
	if got != want {
		t.Errorf("the compiled module's run differs from the interpreted one's:\n%s", aotDiff(got, want))
	}
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Errorf("the program failed:\n%s", want)
	}
	return got, counts
}

// aotDiff shows the first lines where got and want differ.
func aotDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		fmt.Fprintf(&b, "line %d:\n  compiled:    %s\n  interpreted: %s\n", i+1, gl, wl)
		if shown++; shown == 10 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}

// aotCheckRan fails the test unless the compiled code of each of funcs ran.
func aotCheckRan(t *testing.T, c aotCounts, funcs ...int) {
	t.Helper()
	for _, i := range funcs {
		if c.entries[i] == 0 {
			t.Errorf("the compiled code of %s did not run: %v", aotNames[i], c)
		}
	}
}

// aotCheckOutput fails the test unless out has each of lines.
func aotCheckOutput(t *testing.T, out string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(out, line) {
			t.Errorf("the output has no %q:\n%s", line, out)
		}
	}
}

// TestAOTCodeHash checks the hash that binds compiled code: the constants
// are part of it, which co_code alone (marshal_code_bytes) is not, and the
// file name is not.
func TestAOTCodeHash(t *testing.T) {
	hash := func(src, filename string) [32]byte {
		f, ok := vm.AOTTestFunctions(t, src, filename)["f"]
		if !ok {
			t.Fatalf("no hash of f in %q", src)
		}
		return f.Hash
	}
	a := hash("def f(n: int) -> int:\n    return n + 1\n", "a.py")
	b := hash("def f(n: int) -> int:\n    return n + 2\n", "a.py")
	c := hash("def f(n: int) -> int:\n    return n + 1\n", "/elsewhere/c.py")
	d := hash("def f(n: int) -> int:\n    return n + 1.0\n", "a.py")
	if a == b || a == d {
		t.Errorf("functions with other constants have the same hash")
	}
	if a != c {
		t.Errorf("the hash of a function depends on its file name")
	}
}

// TestAOTResults checks that the compiled functions return the
// interpreter's results, bit for bit, on random arguments, int64's bounds
// and 0 among them, and raise its exceptions: the int overflow of a
// compiled + gives the interpreter's int, a division by zero its
// ZeroDivisionError, deep recursion its RecursionError.
func TestAOTResults(t *testing.T) {
	out, c := aotCompare(t, `
import math, random, struct

M = 2**63 - 1
m = -2**63

def fmt(r):
    if isinstance(r, float):
        return 'float ' + struct.pack('<d', r).hex()
    return type(r).__name__ + ' ' + repr(r)

def result(call):
    try:
        return fmt(call())
    except Exception as e:
        return 'raises %s %s' % (type(e).__name__, e)

# Each call is made at a call site of its own (CALL_PY_AOT), in the lambda
# that show is given, and by map (_PyFunction_Vectorcall).
def show(name, args, call):
    f = getattr(aotmod, name)
    print(name, args, result(call), result(lambda: next(map(f, *[[a] for a in args]))))

def direct():
    print(fmt(aotmod.fib(20)), fmt(aotmod.floop(1000)), fmt(aotmod.idiv(-7, 2)),
          fmt(aotmod.hyp(3.0, 4.0)), fmt(aotmod.iadd(M, 1)), fmt(aotmod.iadd(m, -1)),
          fmt(aotmod.idiv2(m, -1)), fmt(aotmod.rec(100)))
for _ in range(3):
    direct()

rng = random.Random(20261219)
ints = [0, 1, -1, 2, -2, 3, M, m, M - 1, m + 1, 2**31, -2**31, 2**53 + 1, 7, -7]
ints += [rng.randrange(m, M + 1) for _ in range(40)]
ints += [rng.randrange(-100, 101) for _ in range(30)]
for n in [0, 1, 2, 3, 10, 20, 25, -1, -7, m, M]:
    show('fib', (n,), lambda: aotmod.fib(n))
for n in [0, 1, 2, 3, 1000, 12345, -1, m]:
    show('floop', (n,), lambda: aotmod.floop(n))
pairs = [(a, b) for a in ints[:15] for b in ints[:15]]
pairs += [(rng.choice(ints), rng.choice(ints)) for _ in range(300)]
for a, b in pairs:
    show('idiv', (a, b), lambda: aotmod.idiv(a, b))
    show('iadd', (a, b), lambda: aotmod.iadd(a, b))
    show('idiv1', (a, b), lambda: aotmod.idiv1(a, b))
    show('idiv2', (a, b), lambda: aotmod.idiv2(a, b))
floats = [0.0, -0.0, 1.0, -1.0, 3.0, 4.0, 0.5, 1e-310, -1e-310, 5e-324, 1e154, 1.5e154,
          1e308, -1e308, math.inf, -math.inf, math.nan, -math.nan, 2.0**-537, 1e-200]
floats += [rng.uniform(-1e6, 1e6) for _ in range(20)]
floats += [struct.unpack('<d', rng.getrandbits(64).to_bytes(8, 'little'))[0] for _ in range(20)]
for x in floats:
    for y in floats[:24]:
        show('hyp', (x, y), lambda: aotmod.hyp(x, y))
for n in [0, 1, 5, 500, -3, m, M]:
    show('rec', (n,), lambda: aotmod.rec(n))
`)
	aotCheckRan(t, c, aotFibIdx, aotFloopIdx, aotIdivIdx, aotHypIdx, aotIaddIdx, aotIdiv1Idx, aotIdiv2Idx, aotRecIdx)
	if c.stops[aotIaddIdx] == 0 || c.stops[aotIdivIdx] == 0 {
		t.Errorf("no compiled + or // overflowed or divided by zero: %v", c)
	}
	if c.unwinds[aotRecIdx] == 0 {
		t.Errorf("no RecursionError unwound compiled frames: %v", c)
	}
	aotCheckOutput(t, out,
		"int 9223372036854775808 int -9223372036854775809 int 18446744073709551618",
		"iadd (9223372036854775807, 9223372036854775807) int 18446744073709551614 int 18446744073709551614\n",
		"idiv (1, 0) raises ZeroDivisionError",
		"idiv (-9223372036854775808, -1) int 9223372036854775808 int 9223372036854775808\n",
		"fib (9223372036854775807,) raises RecursionError",
		"hyp (3.0, 4.0) float 0000000000001440 float 0000000000001440\n",
	)
}

// TestAOTEntries checks which calls run compiled code: a call site
// (CALL_PY_AOT; the first call in the driver's loop, the next ones in
// evalFast), a call with f(*args) (CALL_FUNCTION_EX) and a call from Go
// (_PyFunction_Vectorcall), and the calls with keywords, whose arguments
// aotBindArgs binds.
func TestAOTEntries(t *testing.T) {
	_, c := aotCompare(t, `
def site(a, b):
    return aotmod.idiv(a, b)
print([site(7, i) for i in range(1, 4)])
print(next(map(aotmod.idiv, [7], [2])))
print(aotmod.idiv(*(7, 2)), aotmod.idiv(7, b=2), aotmod.idiv(a=7, b=2))
print(list(map(aotmod.iadd, [1, 2, 3], [4, 5, 6])))
`)
	if c.entries[aotIdivIdx] != 7 || c.entries[aotIaddIdx] != 3 {
		t.Errorf("compiled idiv ran %d times, want 7; compiled iadd %d times, want 3", c.entries[aotIdivIdx], c.entries[aotIaddIdx])
	}
}

// TestAOTTraceback checks that an error in compiled code, at one compiled
// call and at two compiled calls deep, has the interpreter's exception and
// formatted traceback.
func TestAOTTraceback(t *testing.T) {
	out, c := aotCompare(t, `
import traceback

def tb(call):
    try:
        call()
    except BaseException as e:
        print(''.join(traceback.format_exception(e)), end='')
    print('--')

def caller(a, b):
    return aotmod.idiv2(a, b)

for _ in range(2):
    tb(lambda: aotmod.idiv(1, 0))
    tb(lambda: aotmod.idiv1(1, 0))
    tb(lambda: aotmod.idiv2(1, 0))
    tb(lambda: caller(5, 0))
    tb(lambda: next(map(aotmod.idiv2, [1], [0])))
    tb(lambda: aotmod.idiv(2**70, 0))
    tb(lambda: aotmod.hyp(3.0, 'x'))
`)
	aotCheckRan(t, c, aotIdivIdx, aotIdiv1Idx, aotIdiv2Idx)
	if c.unwinds[aotIdiv1Idx] == 0 || c.unwinds[aotIdiv2Idx] == 0 {
		t.Errorf("the error did not unwind the compiled callers: %v", c)
	}
	aotCheckOutput(t, out, `<dir>/aotmod.py", line 16, in idiv`, `<dir>/aotmod.py", line 28, in idiv1`, `<dir>/aotmod.py", line 32, in idiv2`)
}

// TestAOTRecursion checks that compiled code reaches the interpreter's
// recursion limits at the same depth, with the same RecursionError: the
// Python one, and the C one of calls from Go and of a builtin; and that it
// runs recursion as deep as a raised limit allows.
func TestAOTRecursion(t *testing.T) {
	_, c := aotCompare(t, `
import sys, traceback

def depth(f):
    n = 0
    while True:
        try:
            f(n)
        except RecursionError:
            return n
        n += 1

def nested(n):
    return aotmod.rec(n)

sys.setrecursionlimit(80)
print('rec', depth(aotmod.rec))
print('nested', depth(nested))
print('map', depth(lambda n: next(map(aotmod.rec, [n]))))
for f, arg in ((aotmod.rec, 1000), (aotmod.fib, 2**63 - 1)):
    try:
        f(arg)
    except RecursionError as e:
        print(''.join(traceback.format_exception(e)), end='')

# The C recursion: each level of g and h is a call from Go (map), at whose
# end is a compiled function, called at a call site and by map.
sys.setrecursionlimit(10**6)
def g(n):
    if n > 0:
        return next(map(g, [n - 1]))
    return aotmod.hyp(3.0, 4.0)
def h(n):
    if n > 0:
        return next(map(h, [n - 1]))
    return next(map(aotmod.idiv, [7], [2]))
for f in (g, h):
    lo, hi = 0, 1
    while True:
        try:
            f(hi)
        except RecursionError:
            break
        lo, hi = hi, hi * 2
    while hi - lo > 1:
        mid = (lo + hi) // 2
        try:
            f(mid)
            lo = mid
        except RecursionError:
            hi = mid
    try:
        f(hi)
    except RecursionError as e:
        print(f.__name__, lo, f(lo), type(e).__name__, e)

sys.setrecursionlimit(20000)
print(aotmod.rec(15000))
`)
	aotCheckRan(t, c, aotRecIdx, aotFibIdx, aotHypIdx, aotIdivIdx)
	if c.stops[aotRecIdx] == 0 || c.unwinds[aotRecIdx] == 0 {
		t.Errorf("the recursion limit did not stop compiled code: %v", c)
	}
}

// TestAOTGuards checks that the calls whose guards fail, and the code
// whose globals change under it, give the interpreter's results.
func TestAOTGuards(t *testing.T) {
	_, c := aotCompare(t, `
import builtins, math

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
    else:
        print(label, type(r).__name__, repr(r))

class I(int):
    pass

class F(float):
    pass

show('True', lambda: aotmod.fib(True))
show('False', lambda: aotmod.iadd(False, 1))
show('int subclass', lambda: aotmod.fib(I(10)))
show('big int', lambda: aotmod.idiv(2**70, 3))
show('big int sum', lambda: aotmod.iadd(2**64, 1))
show('float for int', lambda: aotmod.fib(10.0))
show('int for float', lambda: aotmod.hyp(3, 4))
show('float subclass', lambda: aotmod.hyp(F(3.0), 4.0))
show('bool for float', lambda: aotmod.hyp(True, 4.0))
show('str', lambda: aotmod.floop('3'))
show('compiled', lambda: aotmod.fib(15))

real_fib = aotmod.fib
saved = real_fib.__code__
def other(n):
    return -n
real_fib.__code__ = other.__code__
show('fib.__code__ = other.__code__', lambda: real_fib(10))
real_fib.__code__ = saved
show('fib.__code__ = saved', lambda: real_fib(10))
real_fib.__code__ = saved.replace()
show('fib.__code__ = saved.replace()', lambda: real_fib(10))
real_fib.__code__ = saved.replace(co_consts=tuple(
    3 if type(k) is int and k == 2 else k for k in saved.co_consts))
show('fib.__code__ with 3 for 2', lambda: real_fib(10))
real_fib.__code__ = saved

aotmod.fib = lambda n: 100
show('fib rebound', lambda: real_fib(10))
aotmod.fib = aotmod.rec
show('fib is rec', lambda: real_fib(10))
calls = []
def spy(n):
    calls.append(n)
    aotmod.fib = real_fib
    return real_fib(n)
aotmod.fib = spy
show('fib rebound once', lambda: real_fib(12))
print(calls)
del aotmod.fib
show('fib deleted', lambda: real_fib(10))
aotmod.fib = real_fib
show('fib restored', lambda: real_fib(10))

real_sqrt = math.sqrt
math.sqrt = lambda x: -1.0
show('math.sqrt rebound', lambda: aotmod.hyp(3.0, 4.0))
math.sqrt = real_sqrt
show('math.sqrt restored', lambda: aotmod.hyp(3.0, 4.0))
class FakeMath:
    @staticmethod
    def sqrt(x):
        return 'fake'
aotmod.math = FakeMath
show('math rebound', lambda: aotmod.hyp(3.0, 4.0))
aotmod.math = math
show('math restored', lambda: aotmod.hyp(3.0, 4.0))

aotmod.range = lambda n: [10, 20]
show('range shadowed', lambda: aotmod.floop(5))
del aotmod.range
show('range unshadowed', lambda: aotmod.floop(5))
real_range = builtins.range
builtins.range = lambda n: [1, 2, 3]
show('builtins.range rebound', lambda: aotmod.floop(5))
builtins.range = real_range
show('builtins.range restored', lambda: aotmod.floop(5))

real_idiv = aotmod.idiv
del aotmod.idiv
show('idiv deleted', lambda: aotmod.idiv2(7, 2))
aotmod.idiv = real_idiv
show('idiv restored', lambda: aotmod.idiv2(7, 2))
`)
	aotCheckRan(t, c, aotFibIdx, aotFloopIdx, aotHypIdx, aotIdiv2Idx, aotRecIdx)
}

// TestAOTMonitoring checks that the interpreter runs the functions while
// sys.settrace or sys.monitoring is on, with the same events, and that
// compiled code whose callee turns monitoring on goes on in the
// interpreter.
func TestAOTMonitoring(t *testing.T) {
	_, c := aotCompare(t, `
import sys

def name(x):
    if isinstance(x, (int, float, str)) or x is None:
        return x
    return getattr(x, '__name__', type(x).__name__)

def calls():
    aotmod.fib(4)
    aotmod.floop(3)
    aotmod.hyp(3.0, 4.0)
    aotmod.idiv2(7, 2)
    next(map(aotmod.iadd, [1], [2]))
    try:
        aotmod.idiv2(1, 0)
    except ZeroDivisionError:
        pass

events = []
def tracer(frame, event, arg):
    events.append((event, frame.f_code.co_name, frame.f_lineno, name(arg)))
    return tracer
sys.settrace(tracer)
calls()
sys.settrace(None)
for e in events:
    print(e)

mon = sys.monitoring
TOOL = 2
mon.use_tool_id(TOOL, 'aot')
E = mon.events
evs = []
def callback(label):
    def f(code, *args):
        evs.append((label, code.co_name) + tuple(name(a) for a in args))
    return f
for event, label in ((E.PY_START, 'PY_START'), (E.PY_RETURN, 'PY_RETURN'), (E.LINE, 'LINE'),
                     (E.CALL, 'CALL'), (E.RAISE, 'RAISE'), (E.PY_UNWIND, 'PY_UNWIND'),
                     (E.JUMP, 'JUMP'), (E.BRANCH_LEFT, 'BRANCH_LEFT'), (E.BRANCH_RIGHT, 'BRANCH_RIGHT')):
    mon.register_callback(TOOL, event, callback(label))
ALL = (E.PY_START | E.PY_RETURN | E.LINE | E.CALL | E.RAISE | E.PY_UNWIND | E.JUMP |
       E.BRANCH_LEFT | E.BRANCH_RIGHT)
mon.set_events(TOOL, ALL)
calls()
mon.set_events(TOOL, 0)
for e in evs:
    print(e)
mon.free_tool_id(TOOL)
`)
	if c.entries != ([aotNumFuncs]int64{}) {
		t.Errorf("compiled code ran while monitoring was on: %v", c)
	}

	_, c = aotCompare(t, `
import sys

mon = sys.monitoring
TOOL = 2
mon.use_tool_id(TOOL, 'aot')
E = mon.events
evs = []
def callback(label):
    def f(code, *args):
        evs.append((label, code.co_name, args[0]))
    return f
EVENTS = (('PY_START', E.PY_START), ('PY_RETURN', E.PY_RETURN), ('LINE', E.LINE),
          ('RAISE', E.RAISE), ('PY_UNWIND', E.PY_UNWIND), ('PY_THROW', E.PY_THROW),
          ('RERAISE', E.RERAISE), ('EXCEPTION_HANDLED', E.EXCEPTION_HANDLED))
ALL = 0
for label, event in EVENTS:
    mon.register_callback(TOOL, event, callback(label))
    ALL |= event

# idiv2 and idiv1 are compiled; idiv1 calls turn_on, which is not, and
# which turns monitoring on: idiv1 and idiv2 go on in the interpreter, with
# their events, also when turn_on raises.
real_idiv = aotmod.idiv
def turn_on(a, b):
    mon.set_events(TOOL, ALL)
    return a // b
aotmod.idiv = turn_on
print(aotmod.idiv2(7, 2))
mon.set_events(TOOL, 0)
try:
    aotmod.idiv2(7, 0)
except ZeroDivisionError as e:
    print('raises', e)
mon.set_events(TOOL, 0)
aotmod.idiv = real_idiv
for e in evs:
    print(e)
mon.free_tool_id(TOOL)
`)
	aotCheckRan(t, c, aotIdiv2Idx, aotIdiv1Idx)
	if c.stops[aotIdiv2Idx] == 0 || c.unwinds[aotIdiv2Idx] == 0 {
		t.Errorf("compiled idiv2 did not stop, or did not unwind, when monitoring came on: %v", c)
	}
}

// TestAOTSignals checks a signal that comes during a compiled loop: the
// handler runs, in the frame that the interpreter gives it, and the result
// is the interpreter's.
func TestAOTSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGUSR1 or setitimer on Windows")
	}
	const handler = `
import os, signal, sys, threading, time

got = []
seen = []
rearm = None
def handler(sig, frame):
    if seen or frame.f_code.co_name != 'floop' or 'i' not in frame.f_locals:
        # A signal that comes before floop's loop runs: the signals come
        # again until one comes while it runs. Or one after the signal
        # that the handler takes, which can come while the handler runs.
        if not seen and rearm is not None:
            rearm()
        return
    seen.append(sig)
    loc = frame.f_locals
    info = [frame.f_code.co_name, frame.f_lineno, sorted(loc)]
    if frame.f_code.co_name == 'floop':
        i, s = loc.get('i'), loc.get('s')
        t = 0.0
        if i is not None:
            for k in range(i + 1):
                t += k * 0.5
        info.append(s == t)
    b = frame.f_back
    info.append((b.f_code.co_name, b.f_lineno) if b is not None else None)
    got.append(info)
`
	// The loops call floop until the handler has run, should the signal
	// come late. The handler takes one signal, the first that comes while
	// floop's loop runs, and the signals come again until it has one: on a
	// loaded CI runner, the first came before the main thread had reached
	// the loop.
	for _, test := range []struct{ name, prog string }{
		{"kill from a thread", handler + `
signal.signal(signal.SIGUSR1, handler)
sys.setswitchinterval(1e-4)
def send():
    while not seen:
        time.sleep(0.001)
        os.kill(os.getpid(), signal.SIGUSR1)
th = threading.Thread(target=send, daemon=True)
th.start()
while not got:
    r = aotmod.floop(10**7)
th.join()
print(r.hex(), got)
`},
		{"raise_signal from a thread", handler + `
signal.signal(signal.SIGUSR1, handler)
sys.setswitchinterval(1e-4)
def send():
    while not seen:
        time.sleep(0.001)
        signal.raise_signal(signal.SIGUSR1)
th = threading.Thread(target=send, daemon=True)
th.start()
while not got:
    r = aotmod.floop(10**7)
th.join()
print(r.hex(), got)
`},
		// No other thread asks for the GIL: the signal comes while the
		// compiled loop runs.
		{"timer", handler + `
signal.signal(signal.SIGALRM, handler)
rearm = lambda: signal.setitimer(signal.ITIMER_REAL, 0.001)
rearm()
try:
    while not got:
        r = aotmod.floop(10**7)
finally:
    signal.setitimer(signal.ITIMER_REAL, 0)
print(r.hex(), got)
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, c := aotCompare(t, test.prog)
			aotCheckRan(t, c, aotFloopIdx)
			if c.stops[aotFloopIdx] == 0 {
				t.Errorf("the compiled loop did not stop: %v", c)
			}
			aotCheckOutput(t, out, "[['floop', 11, ['i', 'n', 's'], True, ('<module>',")
		})
	}
}

// TestAOTGoAPI checks that the cancellation and the step budget of the Go
// API stop a compiled loop as they stop an interpreted one.
func TestAOTGoAPI(t *testing.T) {
	registerAOT(t)
	compiled, interpreted := aotDirs(t)
	lib := vm.AOTLibDir()

	type result struct {
		cancelled, budget string
		steps             int64
		counts            aotCounts
	}
	run := func(dir string, isCompiled bool) result {
		var out bytes.Buffer
		it, err := orochi.New(orochi.Options{
			Stdin:  strings.NewReader(""),
			Stdout: &out,
			Stderr: &out,
			Path:   []string{lib, dir},
		})
		if err != nil {
			t.Fatal(err)
		}
		exception := func(err error, cause error) string {
			t.Helper()
			var exc *orochi.Exception
			if !errors.Is(err, cause) || !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
				t.Fatalf("Run returned %v, want a KeyboardInterrupt that wraps %v\n%s", err, cause, out.String())
			}
			return strings.ReplaceAll(exc.Traceback, dir, "<dir>")
		}
		if err := it.Exec(context.Background(), "import aotmod\n"); err != nil {
			t.Fatalf("import aotmod: %v\n%s", err, out.String())
		}
		var r result
		aotResetCounts()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err = it.Run(ctx, func(th *orochi.Thread) error {
			go func() {
				// The compiled loop runs once floop has been entered.
				for deadline := time.Now().Add(30 * time.Second); isCompiled && aotEntries[aotFloopIdx].Load() == 0 && time.Now().Before(deadline); {
					time.Sleep(time.Millisecond)
				}
				time.Sleep(20 * time.Millisecond)
				cancel()
			}()
			return th.Exec("aotmod.floop(10**12)\n")
		})
		r.cancelled = exception(err, context.Canceled)
		err = it.Run(context.Background(), func(th *orochi.Thread) error {
			th.SetMaxSteps(10_000)
			err := th.Exec("aotmod.floop(10**9)\n")
			r.steps = th.Steps()
			return err
		})
		r.budget = exception(err, orochi.ErrMaxSteps)
		r.counts = aotSnapshot()
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := run(interpreted, false)
	if want.counts != (aotCounts{}) {
		t.Errorf("compiled code ran for the interpreted module: %v", want.counts)
	}
	got := run(compiled, true)
	if got.cancelled != want.cancelled {
		t.Errorf("the traceback of the cancelled compiled loop is\n%s\nwant\n%s", got.cancelled, want.cancelled)
	}
	if got.budget != want.budget || got.steps != want.steps {
		t.Errorf("the budget stopped the compiled loop after %d steps with\n%s\nwant %d steps with\n%s", got.steps, got.budget, want.steps, want.budget)
	}
	if !strings.Contains(got.cancelled, `aotmod.py", line 11, in floop`) {
		t.Errorf("the interrupt is not in the loop:\n%s", got.cancelled)
	}
	// The cancellation stopped the compiled loop; under the budget the
	// interpreter runs floop.
	if got.counts.entries[aotFloopIdx] != 1 || got.counts.stops[aotFloopIdx] != 1 {
		t.Errorf("the compiled loop ran %d times and stopped %d times, want once each", got.counts.entries[aotFloopIdx], got.counts.stops[aotFloopIdx])
	}
}

// BenchmarkAOTKernels measures fib(30) and floop(10**7), interpreted and
// compiled, the best of 5 runs each, and logs the times:
//
//	go test -run '^$' -bench AOTKernels -benchtime 1x -v ./internal/vm
func BenchmarkAOTKernels(b *testing.B) {
	registerAOT(b)
	compiled, interpreted := aotDirs(b)
	aotCounting = false
	defer func() { aotCounting = true }()
	for _, dir := range []string{interpreted, compiled} {
		out := aotRun(dir, `
import time
def best(f):
    times = []
    for _ in range(5):
        start = time.perf_counter()
        f()
        times.append(time.perf_counter() - start)
    return min(times) * 1e3
def fib30():
    return aotmod.fib(30)
def floop7():
    return aotmod.floop(10**7)
print('fib(30) %.1f ms, floop(10**7) %.1f ms' % (best(fib30), best(floop7)))
`)
		b.Logf("%s: %s", filepath.Base(dir), out)
	}
}
