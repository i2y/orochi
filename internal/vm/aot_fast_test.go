package vm_test

// Tests of frameless compiled code (aot_fast.go, aot_closure.go, and
// aotrt/fast.go and closure.go), with Go written by hand for the functions
// of fastSource and fast2Source as orochi-compile generates it. Each test
// runs a program twice, as those of aot_test.go do: with the modules in a
// directory aotc, where their code objects are bound to the Go below, and in
// a directory aoti, where they are not.
//
// The compiled functions look at fastLook wherever they can stop: a test
// makes one look, at any depth of the calls, a stop (_aotfast.force), or
// gives the interpreter pending work there (_aotfast.pend).

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/i2y/orochi/aotrt"
	"github.com/i2y/orochi/internal/vm"
)

const fastSource = `import math
import aotfast2
from aotfast2 import scale2

STEP = 3
RATE = 0.25
count = 0


def fib(n: int) -> int:
    return n if n < 2 else fib(n - 1) + fib(n - 2)


def even(n: int) -> bool:
    if n == 0:
        return True
    return odd(n - 1)


def odd(n: int) -> bool:
    if n == 0:
        return False
    return even(n - 1)


def step(i: int) -> int:
    return i * STEP


def total(n: int) -> int:
    t = 0
    for i in range(n):
        t += step(i)
    return t


def fill(xs: list[int], n: int, d: int) -> int:
    for i in range(n):
        xs[i] = i + 1
    return n // d


def chain(xs: list[int], n: int, d: int) -> int:
    xs[n] = xs[n] + 1
    if n == 0:
        return 100 // d
    r = chain(xs, n - 1, d)
    xs[n] = xs[n] + r
    return r + 1


def guarded(n: int, k: int, d: int) -> int:
    if n == 0:
        return 10 // d
    if n == k:
        try:
            return guarded(n - 1, k, d) + 1
        except ZeroDivisionError:
            return -n
    return guarded(n - 1, k, d) + 1


def tick(k: int) -> int:
    global count
    count = count + k
    return count


def norm(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y) * RATE


def bump(n: int, by: int = 2) -> int:
    return n + by


def bump2(n: int) -> int:
    return bump(n)


def far(n: int) -> int:
    return aotfast2.scale(n) + scale2(n)
`

const fast2Source = `FACTOR = 7


def scale(n: int) -> int:
    return n * FACTOR


def scale2(n: int) -> int:
    return scale(n) * 2
`

const (
	fastPath  = "aotc/aotfast.py"
	fast2Path = "aotc/aotfast2.py"
)

// The functions of the test modules, for the counts.
const (
	fastFib = iota
	fastEven
	fastOdd
	fastStep
	fastTotal
	fastFill
	fastChain
	fastGuarded
	fastTick
	fastNorm
	fastBump
	fastBump2
	fastFar
	fastScale
	fastScale2
	fastNum
)

var fastNames = [fastNum]string{"fib", "even", "odd", "step", "total", "fill", "chain", "guarded", "tick", "norm", "bump", "bump2", "far", "scale", "scale2"}

// fastForms are the codes that the Go below is written for.
var fastForms = [fastNum]aotForm{
	fastFib: {ops: "Nop 1:LoadInt Lt JumpIfFalse Move Return" +
		" 6:LoadGlobal LoadNull LoadInt Subtract 10:Call 11:LoadGlobal LoadNull LoadInt Subtract 15:Call 16:Add Return"},
	fastEven: {ops: "Nop 1:LoadInt Eq JumpIfFalse LoadCommonConstant Return 6:LoadGlobal LoadNull LoadInt Subtract 10:Call Return"},
	fastOdd:  {ops: "Nop 1:LoadInt Eq JumpIfFalse LoadCommonConstant Return 6:LoadGlobal LoadNull LoadInt Subtract 10:Call Return"},
	fastStep: {ops: "Nop 1:Move LoadGlobal Multiply Return"},
	fastTotal: {ops: "Nop 1:LoadInt Move LoadGlobal LoadNull Move Call GetIter" +
		" 8:ForIter Move 10:Move LoadGlobal LoadNull Move 14:Call 15:InplaceAdd Move 17:JumpBackward Return"},
	fastFill: {ops: "Nop 1:LoadGlobal LoadNull Move Call GetIter" +
		" 6:ForIter Move 8:LoadInt Add Move StoreItem 12:JumpBackward 13:FloorDivide Return"},
	fastChain: {ops: "Nop 1:GetItem LoadInt Add Move StoreItem 6:LoadInt Eq JumpIfFalse 9:LoadInt FloorDivide Return" +
		" 12:LoadGlobal LoadNull Move LoadInt Subtract Move 18:Call Move 20:GetItem Add Move StoreItem 24:LoadInt Add Return"},
	fastGuarded: {ops: "Nop 1:LoadInt Eq JumpIfFalse 4:LoadInt FloorDivide Return Eq JumpIfFalse Nop" +
		" 10:LoadGlobal LoadNull LoadInt Subtract Move Move 16:Call 17:LoadInt Add Return" +
		" 20:LoadGlobal LoadNull LoadInt Subtract Move Move 26:Call 27:LoadInt Add Return" +
		" PushExcInfo LoadGlobal CheckExcMatch JumpIfFalse Negative PopExcept Return Reraise PopExcept Reraise"},
	fastTick:   {ops: "Nop 1:LoadGlobal Add StoreGlobal 4:LoadGlobal Return"},
	fastNorm:   {ops: "Nop 1:LoadGlobal LoadMethod Multiply Multiply Add Call LoadGlobal Multiply Return"},
	fastBump:   {ops: "Nop 1:Add Return"},
	fastBump2:  {ops: "Nop 1:LoadGlobal LoadNull Move 4:Call Return"},
	fastFar:    {ops: "Nop 1:LoadGlobal LoadMethod Move 4:Call 5:LoadGlobal LoadNull Move 8:Call 9:Add Return"},
	fastScale:  {ops: "Nop 1:Move LoadGlobal Multiply Return"},
	fastScale2: {ops: "Nop 1:LoadGlobal LoadNull Move 4:Call 5:LoadInt Multiply Return"},
}

// fastF are the compiled functions.
var fastF [fastNum]aotrt.Func

// The names that they depend on, and their closures.
var (
	gFib     = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "fib", Func: &fastF[fastFib]}
	gEven    = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "even", Func: &fastF[fastEven]}
	gOdd     = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "odd", Func: &fastF[fastOdd]}
	gStep    = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "step", Func: &fastF[fastStep]}
	gChain   = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "chain", Func: &fastF[fastChain]}
	gGuarded = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "guarded", Func: &fastF[fastGuarded]}
	gBump    = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "bump", Func: &fastF[fastBump]}
	gBumpBy  = aotrt.Global{Kind: aotrt.GlobalDefault, Of: &gBump, Index: 1}
	gSTEP    = aotrt.Global{Kind: aotrt.GlobalInt, Path: fastPath, Name: "STEP", Int: 3}
	gRATE    = aotrt.Global{Kind: aotrt.GlobalFloat, Path: fastPath, Name: "RATE", Float: 0.25}
	gCount   = aotrt.Global{Kind: aotrt.GlobalVar, Path: fastPath, Name: "count"}
	gRange   = aotrt.Global{Kind: aotrt.GlobalBuiltin, Path: fastPath, Name: "range", Builtin: aotrt.BuiltinRange}
	gMath    = aotrt.Global{Kind: aotrt.GlobalModule, Path: fastPath, Name: "math"}
	gSqrt    = aotrt.Global{Kind: aotrt.GlobalMath, Of: &gMath, Name: "sqrt", Math: aotrt.MathSqrt}
	gFast2   = aotrt.Global{Kind: aotrt.GlobalModule, Path: fastPath, Name: "aotfast2"}
	gScale   = aotrt.Global{Kind: aotrt.GlobalFunc, Of: &gFast2, Name: "scale", Func: &fastF[fastScale]}
	gFACTOR  = aotrt.Global{Kind: aotrt.GlobalInt, Path: fast2Path, Name: "FACTOR", Int: 7}
	gScale2  = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fastPath, Name: "scale2", Func: &fastF[fastScale2]}
	gScale_2 = aotrt.Global{Kind: aotrt.GlobalFunc, Path: fast2Path, Name: "scale", Func: &fastF[fastScale]}

	kFib     = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gFib}}
	kEven    = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gEven, &gOdd}}
	kStep    = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gSTEP}}
	kTotal   = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gRange, &gStep, &gSTEP}}
	kFill    = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gRange}}
	kChain   = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gChain}}
	kGuarded = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gGuarded}}
	kTick    = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gCount}}
	kNorm    = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gMath, &gSqrt, &gRATE}}
	kBump2   = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gBump, &gBumpBy}}
	kFar     = aotrt.Closure{Path: fastPath, Globals: []*aotrt.Global{&gFast2, &gScale, &gFACTOR, &gScale2, &gScale_2}}
	kScale   = aotrt.Closure{Path: fast2Path, Globals: []*aotrt.Global{&gFACTOR}}
	kScale2  = aotrt.Closure{Path: fast2Path, Globals: []*aotrt.Global{&gScale_2, &gFACTOR}}
)

// The counts of the runs: the entries from the interpreter that ran compiled
// code and those that were refused, for work that was pending (with its bits) or
// by the closure, the chains of calls that stopped, and the records by function
// and instruction.
var (
	fastEntries [fastNum]atomic.Int64
	fastPending [fastNum]atomic.Int64
	fastRefused [fastNum]atomic.Int64
	fastBits    atomic.Uint64
	fastDeopts  atomic.Int64
	fastRecs    [fastNum][64]atomic.Int64
)

// fastLooks counts the looks; at the look fastAt (0: none) the code stops, or,
// with fastPend set, gives the interpreter pending work.
var (
	fastLooks atomic.Int64
	fastAt    atomic.Int64
	fastPend  atomic.Pointer[func()]
)

// fastLook reports whether the code is to stop here.
func fastLook() bool {
	n := fastLooks.Add(1)
	if at := fastAt.Load(); at == 0 || n != at {
		return false
	}
	if pend := fastPend.Load(); pend != nil {
		(*pend)()
		return false
	}
	return true
}

// before is aotrt.Before for function i, counted.
func before(ts *aotrt.Thread, i, pc int) *aotrt.Rec {
	fastRecs[i][pc].Add(1)
	return aotrt.Before(ts, &fastF[i], pc)
}

// atCall is aotrt.AtCall for function i, counted.
func atCall(ts *aotrt.Thread, i, pc int) *aotrt.Rec {
	fastRecs[i][pc].Add(1)
	return aotrt.AtCall(ts, &fastF[i], pc)
}

// enter is the test of the entries: the closure k of function i, and no
// pending work.
func enter(ts *aotrt.Thread, fn *aotrt.Function, i int, k *aotrt.Closure) bool {
	if !aotrt.MayCall(ts, aotrt.Room(ts)) {
		fastPending[i].Add(1)
		fastBits.Or(vm.AOTTestBreaker(ts))
		return false
	}
	if !aotrt.Check(ts, fn, k) {
		fastRefused[i].Add(1)
		return false
	}
	fastEntries[i].Add(1)
	return true
}

func materialize(ts *aotrt.Thread, fn *aotrt.Function) aotrt.Value {
	fastDeopts.Add(1)
	return aotrt.Materialize(ts, fn)
}

func goFib(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
	var a, x, y int64
	var ok bool
	in := &fastForms[fastFib]
	if fastLook() {
		goto stop1
	}
	if n < 2 {
		return n, aotrt.Returned
	}
	a, ok = aotrt.SubInt(n, 1)
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop6
	}
	x, st = goFib(ts, room-1, a)
	if st != aotrt.Returned {
		goto call10
	}
	a, ok = aotrt.SubInt(n, 2)
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop11
	}
	y, st = goFib(ts, room-1, a)
	if st != aotrt.Returned {
		goto call15
	}
	r, ok = aotrt.AddInt(x, y)
	if !ok || fastLook() {
		goto stop16
	}
	return r, aotrt.Returned
stop1:
	before(ts, fastFib, 1).Int(0, n)
	return 0, aotrt.Deopt
stop6:
	before(ts, fastFib, 6).Int(0, n)
	return 0, aotrt.Deopt
call10:
	atCall(ts, fastFib, 10).Int(0, n)
	return 0, aotrt.Deopt
stop11:
	{
		rec := before(ts, fastFib, 11)
		rec.Int(0, n)
		rec.Int(in.a(10), x)
	}
	return 0, aotrt.Deopt
call15:
	{
		rec := atCall(ts, fastFib, 15)
		rec.Int(0, n)
		rec.Int(in.a(10), x)
	}
	return 0, aotrt.Deopt
stop16:
	{
		rec := before(ts, fastFib, 16)
		rec.Int(0, n)
		rec.Int(in.b(16), x)
		rec.Int(in.c(16), y)
	}
	return 0, aotrt.Deopt
}

func fibEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastFib, &kFib) {
		return aotrt.Refused()
	}
	r, st := goFib(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goEven(ts *aotrt.Thread, room int, n int64) (r bool, st aotrt.Status) {
	var a int64
	var ok bool
	if fastLook() {
		goto stop1
	}
	if n == 0 {
		return true, aotrt.Returned
	}
	a, ok = aotrt.SubInt(n, 1)
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop6
	}
	r, st = goOdd(ts, room-1, a)
	if st != aotrt.Returned {
		goto call10
	}
	return r, aotrt.Returned
stop1:
	before(ts, fastEven, 1).Int(0, n)
	return false, aotrt.Deopt
stop6:
	before(ts, fastEven, 6).Int(0, n)
	return false, aotrt.Deopt
call10:
	atCall(ts, fastEven, 10).Int(0, n)
	return false, aotrt.Deopt
}

func evenEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastEven, &kEven) {
		return aotrt.Refused()
	}
	r, st := goEven(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Bool(r)
}

func goOdd(ts *aotrt.Thread, room int, n int64) (r bool, st aotrt.Status) {
	var a int64
	var ok bool
	if fastLook() {
		goto stop1
	}
	if n == 0 {
		return false, aotrt.Returned
	}
	a, ok = aotrt.SubInt(n, 1)
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop6
	}
	r, st = goEven(ts, room-1, a)
	if st != aotrt.Returned {
		goto call10
	}
	return r, aotrt.Returned
stop1:
	before(ts, fastOdd, 1).Int(0, n)
	return false, aotrt.Deopt
stop6:
	before(ts, fastOdd, 6).Int(0, n)
	return false, aotrt.Deopt
call10:
	atCall(ts, fastOdd, 10).Int(0, n)
	return false, aotrt.Deopt
}

func oddEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastOdd, &kEven) {
		return aotrt.Refused()
	}
	r, st := goOdd(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Bool(r)
}

func goStep(ts *aotrt.Thread, i int64) (r int64, st aotrt.Status) {
	r, ok := aotrt.MulInt(i, 3)
	if !ok || fastLook() {
		before(ts, fastStep, 1).Int(0, i)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func stepEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	i, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastStep, &kStep) {
		return aotrt.Refused()
	}
	r, st := goStep(ts, i)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goTotal(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
	var t, i, k, left, x, sum int64
	var ok, bound bool
	in := &fastForms[fastTotal]
	if fastLook() {
		goto stop1
	}
	left = max(n, 0)
header:
	if fastLook() {
		goto stop8
	}
	if left == 0 {
		return t, aotrt.Returned
	}
	i, bound = k, true
	k++
	left--
	if fastLook() || !aotrt.MayCall(ts, room) {
		goto stop10
	}
	x, st = goStep(ts, i)
	if st != aotrt.Returned {
		goto call14
	}
	sum, ok = aotrt.AddInt(t, x)
	if !ok || fastLook() {
		goto stop15
	}
	t = sum
	if fastLook() || aotrt.Breaker(ts) {
		goto stop17
	}
	goto header
stop1:
	before(ts, fastTotal, 1).Int(0, n)
	return 0, aotrt.Deopt
stop8:
	{
		rec := before(ts, fastTotal, 8)
		rec.Int(0, n)
		rec.Int(1, t)
		if bound {
			rec.Int(2, i)
		}
		rec.RangeIter(in.b(8), k, 1, left)
	}
	return 0, aotrt.Deopt
stop10:
	{
		rec := before(ts, fastTotal, 10)
		rec.Int(0, n)
		rec.Int(1, t)
		rec.Int(2, i)
		rec.RangeIter(in.b(8), k, 1, left)
	}
	return 0, aotrt.Deopt
call14:
	{
		rec := atCall(ts, fastTotal, 14)
		rec.Int(0, n)
		rec.Int(1, t)
		rec.Int(2, i)
		rec.RangeIter(in.b(8), k, 1, left)
		rec.Int(in.b(15), t)
	}
	return 0, aotrt.Deopt
stop15:
	{
		rec := before(ts, fastTotal, 15)
		rec.Int(0, n)
		rec.Int(1, t)
		rec.Int(2, i)
		rec.RangeIter(in.b(8), k, 1, left)
		rec.Int(in.b(15), t)
		rec.Int(in.c(15), x)
	}
	return 0, aotrt.Deopt
stop17:
	{
		rec := before(ts, fastTotal, 17)
		rec.Int(0, n)
		rec.Int(1, t)
		rec.Int(2, i)
		rec.RangeIter(in.b(8), k, 1, left)
	}
	return 0, aotrt.Deopt
}

func totalEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastTotal, &kTotal) {
		return aotrt.Refused()
	}
	r, st := goTotal(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goFill(ts *aotrt.Thread, xs aotrt.Value, n, d int64) (r int64, st aotrt.Status) {
	var i, k, left int64
	var ok, bound bool
	in := &fastForms[fastFill]
	if fastLook() {
		goto stop1
	}
	left = max(n, 0)
header:
	if fastLook() {
		goto stop6
	}
	if left == 0 {
		goto end
	}
	i, bound = k, true
	k++
	left--
	if fastLook() || i >= aotrt.ListLen(xs) {
		goto stop8
	}
	aotrt.ListSetItem(xs, i, aotrt.Int(i+1))
	if fastLook() || aotrt.Breaker(ts) {
		goto stop12
	}
	goto header
end:
	if d == 0 {
		goto stop13
	}
	r, ok = aotrt.FloorDivInt(n, d)
	if !ok || fastLook() {
		goto stop13
	}
	return r, aotrt.Returned
stop1:
	{
		rec := before(ts, fastFill, 1)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop6:
	{
		rec := before(ts, fastFill, 6)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		if bound {
			rec.Int(3, i)
		}
		rec.RangeIter(in.b(6), k, 1, left)
	}
	return 0, aotrt.Deopt
stop8:
	{
		rec := before(ts, fastFill, 8)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		rec.Int(3, i)
		rec.RangeIter(in.b(6), k, 1, left)
	}
	return 0, aotrt.Deopt
stop12:
	{
		rec := before(ts, fastFill, 12)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		rec.Int(3, i)
		rec.RangeIter(in.b(6), k, 1, left)
	}
	return 0, aotrt.Deopt
stop13:
	{
		rec := before(ts, fastFill, 13)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		if bound {
			rec.Int(3, i)
		}
	}
	return 0, aotrt.Deopt
}

func fillEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[1])
	d, _ := aotrt.AsInt(args[2])
	if !enter(ts, fn, fastFill, &kFill) {
		return aotrt.Refused()
	}
	r, st := goFill(ts, args[0], n, d)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goChain(ts *aotrt.Thread, room int, xs aotrt.Value, n, d int64) (r int64, st aotrt.Status) {
	var v aotrt.Value
	var a, x int64
	var ok bool
	if fastLook() || n < 0 || n >= aotrt.ListLen(xs) {
		goto stop1
	}
	v, _ = aotrt.ListItem(xs, n)
	x, ok = aotrt.AsInt(v)
	if !ok {
		goto stop1
	}
	x, ok = aotrt.AddInt(x, 1)
	if !ok {
		goto stop1
	}
	aotrt.ListSetItem(xs, n, aotrt.Int(x))
	if fastLook() {
		goto stop6
	}
	if n == 0 {
		if d == 0 {
			goto stop9
		}
		r, ok = aotrt.FloorDivInt(100, d)
		if !ok || fastLook() {
			goto stop9
		}
		return r, aotrt.Returned
	}
	a, ok = aotrt.SubInt(n, 1)
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop12
	}
	r, st = goChain(ts, room-1, xs, a, d)
	if st != aotrt.Returned {
		goto call18
	}
	v, ok = aotrt.ListItem(xs, n)
	if !ok || fastLook() {
		goto stop20
	}
	x, ok = aotrt.AsInt(v)
	if !ok {
		goto stop20
	}
	x, ok = aotrt.AddInt(x, r)
	if !ok {
		goto stop20
	}
	aotrt.ListSetItem(xs, n, aotrt.Int(x))
	x, ok = aotrt.AddInt(r, 1)
	if !ok || fastLook() {
		goto stop24
	}
	return x, aotrt.Returned
stop1:
	{
		rec := before(ts, fastChain, 1)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop6:
	{
		rec := before(ts, fastChain, 6)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop9:
	{
		rec := before(ts, fastChain, 9)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop12:
	{
		rec := before(ts, fastChain, 12)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
call18:
	{
		rec := atCall(ts, fastChain, 18)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop20:
	{
		rec := before(ts, fastChain, 20)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		rec.Int(3, r)
	}
	return 0, aotrt.Deopt
stop24:
	{
		rec := before(ts, fastChain, 24)
		rec.Value(0, xs)
		rec.Int(1, n)
		rec.Int(2, d)
		rec.Int(3, r)
	}
	return 0, aotrt.Deopt
}

func chainEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[1])
	d, _ := aotrt.AsInt(args[2])
	if !enter(ts, fn, fastChain, &kChain) {
		return aotrt.Refused()
	}
	r, st := goChain(ts, aotrt.Room(ts)-1, args[0], n, d)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goGuarded(ts *aotrt.Thread, room int, n, k, d int64) (r int64, st aotrt.Status) {
	var a, x int64
	var ok bool
	in := &fastForms[fastGuarded]
	if fastLook() {
		goto stop1
	}
	if n == 0 {
		if d == 0 {
			goto stop4
		}
		r, ok = aotrt.FloorDivInt(10, d)
		if !ok || fastLook() {
			goto stop4
		}
		return r, aotrt.Returned
	}
	a, ok = aotrt.SubInt(n, 1)
	if n == k {
		if !ok || fastLook() || !aotrt.MayCall(ts, room) {
			goto stop10
		}
		x, st = goGuarded(ts, room-1, a, k, d)
		if st != aotrt.Returned {
			goto call16
		}
		r, ok = aotrt.AddInt(x, 1)
		if !ok || fastLook() {
			goto stop17
		}
		return r, aotrt.Returned
	}
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		goto stop20
	}
	x, st = goGuarded(ts, room-1, a, k, d)
	if st != aotrt.Returned {
		goto call26
	}
	r, ok = aotrt.AddInt(x, 1)
	if !ok || fastLook() {
		goto stop27
	}
	return r, aotrt.Returned
stop1:
	{
		rec := before(ts, fastGuarded, 1)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop4:
	{
		rec := before(ts, fastGuarded, 4)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop10:
	{
		rec := before(ts, fastGuarded, 10)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
call16:
	{
		rec := atCall(ts, fastGuarded, 16)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop17:
	{
		rec := before(ts, fastGuarded, 17)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
		rec.Int(in.a(16), x)
	}
	return 0, aotrt.Deopt
stop20:
	{
		rec := before(ts, fastGuarded, 20)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
call26:
	{
		rec := atCall(ts, fastGuarded, 26)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
	}
	return 0, aotrt.Deopt
stop27:
	{
		rec := before(ts, fastGuarded, 27)
		rec.Int(0, n)
		rec.Int(1, k)
		rec.Int(2, d)
		rec.Int(in.a(26), x)
	}
	return 0, aotrt.Deopt
}

func guardedEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	k, _ := aotrt.AsInt(args[1])
	d, _ := aotrt.AsInt(args[2])
	if !enter(ts, fn, fastGuarded, &kGuarded) {
		return aotrt.Refused()
	}
	r, st := goGuarded(ts, aotrt.Room(ts)-1, n, k, d)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goTick(ts *aotrt.Thread, k int64) (r int64, st aotrt.Status) {
	c, ok := aotrt.AsInt(aotrt.GlobalValue(ts, &gCount))
	if ok {
		c, ok = aotrt.AddInt(c, k)
	}
	if !ok || fastLook() {
		before(ts, fastTick, 1).Int(0, k)
		return 0, aotrt.Deopt
	}
	aotrt.SetGlobalValue(ts, &gCount, aotrt.Int(c))
	if fastLook() {
		before(ts, fastTick, 4).Int(0, k)
		return 0, aotrt.Deopt
	}
	return c, aotrt.Returned
}

func tickEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	k, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastTick, &kTick) {
		return aotrt.Refused()
	}
	r, st := goTick(ts, k)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goNorm(ts *aotrt.Thread, x, y float64) (r float64, st aotrt.Status) {
	r = math.Sqrt(float64(x*x) + float64(y*y))
	if r != r || fastLook() {
		rec := before(ts, fastNorm, 1)
		rec.Float(0, x)
		rec.Float(1, y)
		return 0, aotrt.Deopt
	}
	return r * 0.25, aotrt.Returned
}

func normEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	x, _ := aotrt.AsFloat(args[0])
	y, _ := aotrt.AsFloat(args[1])
	if !enter(ts, fn, fastNorm, &kNorm) {
		return aotrt.Refused()
	}
	r, st := goNorm(ts, x, y)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Float(r)
}

func goBump(ts *aotrt.Thread, n, by int64) (r int64, st aotrt.Status) {
	r, ok := aotrt.AddInt(n, by)
	if !ok || fastLook() {
		rec := before(ts, fastBump, 1)
		rec.Int(0, n)
		rec.Int(1, by)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func bumpEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	by, _ := aotrt.AsInt(args[1])
	fastEntries[fastBump].Add(1)
	r, st := goBump(ts, n, by)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goBump2(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
	by, ok := aotrt.AsInt(aotrt.GlobalValue(ts, &gBumpBy))
	if !ok || fastLook() || !aotrt.MayCall(ts, room) {
		before(ts, fastBump2, 1).Int(0, n)
		return 0, aotrt.Deopt
	}
	r, st = goBump(ts, n, by)
	if st != aotrt.Returned {
		atCall(ts, fastBump2, 4).Int(0, n)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func bump2Entry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastBump2, &kBump2) {
		return aotrt.Refused()
	}
	r, st := goBump2(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goScale(ts *aotrt.Thread, n int64) (r int64, st aotrt.Status) {
	r, ok := aotrt.MulInt(n, 7)
	if !ok || fastLook() {
		before(ts, fastScale, 1).Int(0, n)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func scaleEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastScale, &kScale) {
		return aotrt.Refused()
	}
	r, st := goScale(ts, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goScale2(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
	var x int64
	var ok bool
	in := &fastForms[fastScale2]
	if fastLook() || !aotrt.MayCall(ts, room) {
		before(ts, fastScale2, 1).Int(0, n)
		return 0, aotrt.Deopt
	}
	x, st = goScale(ts, n)
	if st != aotrt.Returned {
		atCall(ts, fastScale2, 4).Int(0, n)
		return 0, aotrt.Deopt
	}
	r, ok = aotrt.MulInt(x, 2)
	if !ok || fastLook() {
		rec := before(ts, fastScale2, 5)
		rec.Int(0, n)
		rec.Int(in.a(4), x)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func scale2Entry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastScale2, &kScale2) {
		return aotrt.Refused()
	}
	r, st := goScale2(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

func goFar(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
	var x, y int64
	var ok bool
	in := &fastForms[fastFar]
	if fastLook() || !aotrt.MayCall(ts, room) {
		before(ts, fastFar, 1).Int(0, n)
		return 0, aotrt.Deopt
	}
	x, st = goScale(ts, n)
	if st != aotrt.Returned {
		atCall(ts, fastFar, 4).Int(0, n)
		return 0, aotrt.Deopt
	}
	if fastLook() || !aotrt.MayCall(ts, room) {
		rec := before(ts, fastFar, 5)
		rec.Int(0, n)
		rec.Int(in.a(4), x)
		return 0, aotrt.Deopt
	}
	y, st = goScale2(ts, room-1, n)
	if st != aotrt.Returned {
		rec := atCall(ts, fastFar, 8)
		rec.Int(0, n)
		rec.Int(in.a(4), x)
		return 0, aotrt.Deopt
	}
	r, ok = aotrt.AddInt(x, y)
	if !ok || fastLook() {
		rec := before(ts, fastFar, 9)
		rec.Int(0, n)
		rec.Int(in.b(9), x)
		rec.Int(in.c(9), y)
		return 0, aotrt.Deopt
	}
	return r, aotrt.Returned
}

func farEntry(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
	n, _ := aotrt.AsInt(args[0])
	if !enter(ts, fn, fastFar, &kFar) {
		return aotrt.Refused()
	}
	r, st := goFar(ts, aotrt.Room(ts)-1, n)
	if st != aotrt.Returned {
		return materialize(ts, fn)
	}
	return aotrt.Int(r)
}

var fastRegisterOnce sync.Once

// registerFast registers the compiled functions and their closures.
func registerFast(t testing.TB) {
	fastRegisterOnce.Do(func() {
		type entry = func(*aotrt.Thread, *aotrt.Function, []aotrt.Value) aotrt.Value
		const i, l, f = aotrt.ArgInt, aotrt.ArgList, aotrt.ArgFloat
		funcs := [fastNum]struct {
			args  []aotrt.Arg
			entry entry
		}{
			fastFib:     {[]aotrt.Arg{i}, fibEntry},
			fastEven:    {[]aotrt.Arg{i}, evenEntry},
			fastOdd:     {[]aotrt.Arg{i}, oddEntry},
			fastStep:    {[]aotrt.Arg{i}, stepEntry},
			fastTotal:   {[]aotrt.Arg{i}, totalEntry},
			fastFill:    {[]aotrt.Arg{l, i, i}, fillEntry},
			fastChain:   {[]aotrt.Arg{l, i, i}, chainEntry},
			fastGuarded: {[]aotrt.Arg{i, i, i}, guardedEntry},
			fastTick:    {[]aotrt.Arg{i}, tickEntry},
			fastNorm:    {[]aotrt.Arg{f, f}, normEntry},
			fastBump:    {[]aotrt.Arg{i, i}, bumpEntry},
			fastBump2:   {[]aotrt.Arg{i}, bump2Entry},
			fastFar:     {[]aotrt.Arg{i}, farEntry},
			fastScale:   {[]aotrt.Arg{i}, scaleEntry},
			fastScale2:  {[]aotrt.Arg{i}, scale2Entry},
		}
		codes := vm.AOTTestFunctions(t, fastSource, "aotfast.py")
		codes2 := vm.AOTTestFunctions(t, fast2Source, "aotfast2.py")
		for n, fn := range funcs {
			path, all := fastPath, codes
			if n == fastScale || n == fastScale2 {
				path, all = fast2Path, codes2
			}
			code, ok := all[fastNames[n]]
			if !ok || code.Argcount != len(fn.args) {
				t.Fatalf("the test modules have no function %s of %d parameters", fastNames[n], len(fn.args))
			}
			fastForms[n].of(t, fastNames[n], code.Code)
			fastF[n] = aotrt.Func{
				Path:        path,
				Qualname:    fastNames[n],
				Firstlineno: code.Firstlineno,
				Hash:        code.Hash,
				Args:        fn.args,
				Entry:       fn.entry,
			}
			aotrt.Register(&fastF[n])
		}
		for _, k := range []*aotrt.Closure{&kFib, &kEven, &kStep, &kTotal, &kFill, &kChain, &kGuarded, &kTick, &kNorm, &kBump2, &kFar, &kScale, &kScale2} {
			aotrt.RegisterClosure(k)
		}
	})
}

// The module _aotfast of the test programs:
//
//	force(n)     the nth look from now on stops
//	pend(n, f)   the nth look from now on makes f() pending work
//	looks()      the number of looks since then, in the compiled run

func fastForceMethod(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	n, _ := aotrt.AsInt(args[0])
	fastPend.Store(nil)
	fastLooks.Store(0)
	fastAt.Store(n)
	return vm.Py_None
}

func fastPendMethod(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	n, _ := aotrt.AsInt(args[0])
	pend := vm.AOTTestPend(ts, args[1])
	fastPend.Store(&pend)
	fastLooks.Store(0)
	fastAt.Store(n)
	return vm.Py_None
}

func fastLooksMethod(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	return aotrt.Int(fastLooks.Load())
}

// fastModule is the built-in module _aotfast of the test runs.
var fastModule = vm.BuiltinModule{Name: "_aotfast", Init: func(ts *vm.ThreadState) vm.Value {
	return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
		MName: "_aotfast",
		MMethods: []vm.PyMethodDef{
			{MlName: "force", MlMeth: fastForceMethod, MlFlags: vm.METH_FASTCALL},
			{MlName: "pend", MlMeth: fastPendMethod, MlFlags: vm.METH_FASTCALL},
			{MlName: "looks", MlMeth: fastLooksMethod, MlFlags: vm.METH_FASTCALL},
			{MlName: "count", MlMeth: fastCountMethod, MlFlags: vm.METH_FASTCALL},
		},
		MSlots: []vm.PyModuleDef_Slot{
			{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
			{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
		},
	})
}}

// fastCount is the sum of what the program gave _aotfast.count.
var fastCount atomic.Int64

func fastCountMethod(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	n, _ := aotrt.AsInt(args[0])
	fastCount.Add(n)
	return vm.Py_None
}

// fastDirs writes the test modules to the directories aotc, whose code
// objects bind, and aoti, whose code objects do not.
func fastDirs(t testing.TB) (compiled, interpreted string) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"aotc", "aoti"} {
		dir := filepath.Join(root, d)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, src := range map[string]string{"aotfast.py": fastSource, "aotfast2.py": fast2Source} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return filepath.Join(root, "aotc"), filepath.Join(root, "aoti")
}

func fastReset() {
	fastCount.Store(0)
	fastPend.Store(nil)
	fastAt.Store(0)
	fastLooks.Store(0)
	fastDeopts.Store(0)
	fastBits.Store(0)
	for i := range fastNum {
		fastEntries[i].Store(0)
		fastPending[i].Store(0)
		fastRefused[i].Store(0)
		for pc := range fastRecs[i] {
			fastRecs[i][pc].Store(0)
		}
	}
}

// fastRun runs prog in-process, as a program's main module, with the test
// modules of dir imported.
func fastRun(dir, prog string) string {
	src := "import sys\nsys.path.insert(0, " + strconv.Quote(dir) + ")\nimport _aotfast, aotfast, aotfast2\nfrom aotfast import *\n" + prog
	stdout, stderr, status := vm.RunOrochiWith(src, fastModule)
	out := stdout + "-- stderr\n" + stderr + "-- exit status " + strconv.Itoa(status) + "\n"
	return strings.ReplaceAll(out, dir, "<dir>")
}

// fastCompare runs prog with the interpreted modules and with the compiled
// ones, fails the test when the two print anything different or compiled code
// ran for the interpreted modules, and returns the output. The counts are
// those of the compiled run.
func fastCompare(t *testing.T, prog string) string {
	t.Helper()
	registerFast(t)
	compiled, interpreted := fastDirs(t)
	fastReset()
	want := fastRun(interpreted, prog)
	for i := range fastNum {
		if fastEntries[i].Load() != 0 {
			t.Errorf("compiled code of %s ran for the interpreted modules", fastNames[i])
		}
	}
	fastReset()
	got := fastRun(compiled, prog)
	if got != want {
		t.Errorf("the compiled modules' run differs from the interpreted ones':\n%s", aotDiff(got, want))
	}
	if !strings.Contains(want, "-- exit status 0\n") {
		t.Errorf("the program failed:\n%s", want)
	}
	return got
}

// fastRan fails the test unless compiled code of each of funcs was entered
// from the interpreter.
func fastRan(t *testing.T, funcs ...int) {
	t.Helper()
	for _, i := range funcs {
		if fastEntries[i].Load() == 0 {
			t.Errorf("the compiled code of %s did not run", fastNames[i])
		}
	}
}

// fastRecorded fails the test unless each of the instructions pcs of function
// i had a record.
func fastRecorded(t *testing.T, i int, pcs ...int) {
	t.Helper()
	for _, pc := range pcs {
		if fastRecs[i][pc].Load() == 0 {
			t.Errorf("no compiled call of %s stopped at %d", fastNames[i], pc)
		}
	}
}

// fastShow is Python code whose show returns the result of a call as text, or
// its exception with the frames of the traceback and what they hold.
const fastShow = `
import struct
def fmt(v):
    if isinstance(v, float):
        return 'float ' + struct.pack('<d', v).hex()
    return type(v).__name__ + ' ' + repr(v)
def entry(frame, lineno, lasti):
    return '%s:%s@%d(%s)' % (frame.f_code.co_name, lineno, lasti,
        ', '.join('%s=%s' % (k, fmt(v)) for k, v in sorted(frame.f_locals.items())))
def show(f, *args):
    try:
        return fmt(f(*args))
    except Exception as e:
        out = ['raises %s: %s' % (type(e).__name__, e)]
        tb = e.__traceback__.tb_next
        while tb is not None:
            out.append(entry(tb.tb_frame, tb.tb_lineno, tb.tb_lasti))
            tb = tb.tb_next
        return ' '.join(out)
`

// TestAOTFastStops makes every look of the compiled functions a stop, at
// every depth of the calls: results, exceptions, their tracebacks with the
// locals of the frames, and the stores into lists and globals are the
// interpreter's.
func TestAOTFastStops(t *testing.T) {
	out := fastCompare(t, fastShow+`
M = 2**63 - 1
calls = [
    ('fib', lambda: show(fib, 5)),
    ('even', lambda: show(even, 7)),
    ('odd', lambda: show(odd, 6)),
    ('step', lambda: show(step, 6)),
    ('step M', lambda: show(step, M)),
    ('total', lambda: show(total, 4)),
    ('total 0', lambda: show(total, 0)),
    ('norm', lambda: show(norm, 3.0, 4.0)),
    ('bump', lambda: show(bump, 3, 4)),
    ('bump2', lambda: show(bump2, 3)),
    ('bump2 M', lambda: show(bump2, M)),
    ('far', lambda: show(far, 3)),
    ('far M', lambda: show(far, M // 8)),
    ('guarded', lambda: show(guarded, 4, 9, 2)),
    ('guarded 0', lambda: show(guarded, 4, 9, 0)),
]
for k in range(5):
    calls += [('guarded %d' % k, lambda k=k: show(guarded, 4, k, 3)),
              ('guarded 0 %d' % k, lambda k=k: show(guarded, 4, k, 0))]
def lists(f, size, n, d):
    xs = [0] * size
    return show(f, xs, n, d), xs
for size, n, d in [(4, 4, 2), (4, 4, 0), (3, 5, 1), (5, 4, 3), (2, -1, 7)]:
    calls += [('fill %d %d %d' % (size, n, d), lambda s=size, n=n, d=d: lists(fill, s, n, d)),
              ('chain %d %d %d' % (size, n, d), lambda s=size, n=n, d=d: lists(chain, s, n, d))]
def ticks():
    aotfast.count = M - 4
    r = [show(tick, 1), show(tick, 2), aotfast.count, show(tick, 3), aotfast.count, show(tick, 1)]
    aotfast.count = 'x'
    return r + [show(tick, 1)]
calls.append(('ticks', ticks))

for name, call in calls:
    print(name, call())
    # More stops than any of the calls has looks.
    for n in range(1, 90):
        _aotfast.force(n)
        r = call()
        _aotfast.force(0)
        print(name, n, r)
`)
	fastRan(t, fastFib, fastEven, fastOdd, fastStep, fastTotal, fastFill, fastChain, fastGuarded, fastTick, fastNorm, fastBump, fastBump2, fastFar)
	fastRecorded(t, fastFib, 1, 6, 10, 11, 15, 16)
	fastRecorded(t, fastEven, 1, 6, 10)
	fastRecorded(t, fastOdd, 1, 6, 10)
	fastRecorded(t, fastStep, 1)
	fastRecorded(t, fastTotal, 1, 8, 10, 14, 15, 17)
	fastRecorded(t, fastFill, 1, 6, 8, 12, 13)
	fastRecorded(t, fastChain, 1, 6, 9, 12, 18, 20, 24)
	fastRecorded(t, fastGuarded, 1, 4, 10, 16, 17, 20, 26, 27)
	fastRecorded(t, fastTick, 1, 4)
	fastRecorded(t, fastNorm, 1)
	fastRecorded(t, fastBump, 1)
	fastRecorded(t, fastBump2, 1, 4)
	fastRecorded(t, fastScale, 1)
	fastRecorded(t, fastScale2, 1, 4, 5)
	fastRecorded(t, fastFar, 1, 4, 5, 8, 9)
	aotCheckOutput(t, out,
		"step M int 27670116110564327421\n",
		"guarded 0 raises ZeroDivisionError: division by zero guarded:60@",
		"guarded 0 2 int 0\n",
	)
	if testing.Verbose() {
		fmt.Println(fastDeopts.Load(), "chains stopped")
	}
}

// TestAOTFastRecursion checks that frameless calls reach the interpreter's
// recursion limit at the same depth, with the same RecursionError and the
// same frames, wherever it is caught, and that they recurse as deep as a
// raised limit allows, deeper than the frameless calls of one chain may.
func TestAOTFastRecursion(t *testing.T) {
	fastCompare(t, fastShow+`
import traceback

def depth(f, *more):
    n = 0
    while True:
        try:
            f(n, *more)
        except RecursionError:
            return n
        n += 1

def nested(n):
    return guarded(n, -1, 3)

for limit in (60, 61, 75, 200):
    sys.setrecursionlimit(limit)
    print(limit, depth(even), depth(odd), depth(guarded, -1, 3), depth(nested),
          depth(lambda n: next(map(even, [n]))),
          depth(lambda n: chain([0] * (n + 1), n, 3)))

sys.setrecursionlimit(70)
for f, args in ((even, (1000,)), (fib, (2**63 - 1,)), (guarded, (1000, 3, 5)), (guarded, (1000, 980, 5))):
    try:
        f(*args)
    except RecursionError as e:
        print(''.join(traceback.format_exception(e)), end='')
        n = 0
        tb = e.__traceback__
        while tb is not None:
            n += 1
            last = entry(tb.tb_frame, tb.tb_lineno, tb.tb_lasti)
            tb = tb.tb_next
        print(n, last)

# A RecursionError caught at each depth, by a frame that is materialized.
def catching(n, k):
    if n == k:
        try:
            return even(10**6)
        except RecursionError as e:
            tb, d = e.__traceback__, 0
            while tb is not None:
                tb, d = tb.tb_next, d + 1
            return d, even(k // 2)
    return catching(n + 1, k)
print([catching(0, k) for k in range(0, 40, 7)])

xs = [0] * 100
print(show(chain, xs, 99, 7), xs)

for limit, n in ((12000, 11000), (120000, 100001)):
    sys.setrecursionlimit(limit)
    xs = [0] * (n + 1)
    print(even(n), odd(n), guarded(n, -1, 3), guarded(n, 5, 0), guarded(n, n - 7, 0), chain(xs, n, 5), sum(xs))
`)
	fastRan(t, fastEven, fastOdd, fastGuarded, fastChain)
}

// fastStates is Python code: states(f, *args) is the set of the states of the
// interpreter in the call f(*args): at each of its events, those of the
// instructions included, the frames from the innermost up to the call.
const fastStates = fastShow + `
def snap(frame):
    if not frame.f_code.co_filename.endswith('aotfast.py'):
        return ''
    out = []
    while frame.f_code.co_name != 'show':
        out.append(entry(frame, frame.f_lineno, frame.f_lasti))
        frame = frame.f_back
    return ' '.join(reversed(out)) + ' '

def states(run):
    seen = set()
    def tracer(frame, event, arg):
        # Only in the functions that run again after this: the opcode events of
        # another one, such as the callback of a weak reference that comes now,
        # would keep the monitoring on, and with it the compiled code out.
        frame.f_trace_opcodes = frame.f_code.co_filename.endswith('aotfast.py')
        seen.add(snap(frame))
        return tracer
    sys.settrace(tracer)
    try:
        run()
    finally:
        sys.settrace(None)
    return seen

runs = []
def add(f, args):
    def run():
        return show(f, *args())
    runs.append((f.__name__, run))
add(fib, lambda: (5,))
add(even, lambda: (9,))
add(total, lambda: (6,))
add(fill, lambda: ([0] * 5, 5, 0))
add(chain, lambda: ([0] * 6, 5, 1))
add(guarded, lambda: (6, 4, 0))
add(far, lambda: (5,))
add(bump2, lambda: (5,))

def attempt(run, n, work):
    # Work that is pending at the end of run runs before the return, or in
    # the next call.
    _aotfast.pend(n, work)
    try:
        r = run()
        _aotfast.force(0)
    except KeyError:
        r = 'outside'
        _aotfast.force(0)
    return r
`

// TestAOTFastPending gives the interpreter pending work at every look of the
// compiled functions. The work, which runs Python code, sees frames that the
// interpreter has at one of its instructions, with their locals; an exception
// that it raises has the traceback of these frames, and the call goes on with
// the interpreter's result.
func TestAOTFastPending(t *testing.T) {
	fastCompare(t, fastStates+`
for name, run in runs:
    known = states(run)
    want = run()
    bad = 0
    for n in range(1, 80):
        got = []
        def work():
            got.append(snap(sys._getframe(1)))
        r = attempt(run, n, work)
        for s in got:
            if s and s not in known:
                bad += 1
                if bad < 3: print(name, n, 'unknown state', s)
            _aotfast.count(1 if s else 0)
        if r != want:
            print(name, n, 'result', r)

        # An exception of the work goes through the frames that it saw.
        got.clear()
        def work():
            got.append(snap(sys._getframe(1)))
            raise KeyError('from the work')
        r = attempt(run, n, work)
        if got and got[0]:
            if not r.startswith("raises KeyError: 'from the work' " + got[0] + 'work:'):
                print(name, n, 'traceback', r, 'frames', got[0])
            _aotfast.count(1)
    print(name, bad)
`)
	fastRan(t, fastFib, fastEven, fastTotal, fastFill, fastChain, fastGuarded, fastFar, fastBump2)
	for i := range fastNum {
		t.Logf("%s: %d entered, %d refused, %d for work", fastNames[i], fastEntries[i].Load(), fastRefused[i].Load(), fastPending[i].Load())
	}
	t.Logf("%d works, pending at entries: %#x", fastCount.Load(), fastBits.Load())
	if n := fastCount.Load(); n < 100 {
		t.Errorf("the work ran %d times for the compiled code", n)
	}
}
