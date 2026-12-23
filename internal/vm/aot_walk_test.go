package vm

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// aotWalker is compiled code for any code object, to test the runtime of
// framed compiled code with every program there is: Go that performs the
// instructions of the code one after the other with the generic operations,
// in the frame, as code generated without any type would. It takes calls
// (Entry), frames that the interpreter has pushed (Start) and loops
// (AOTLoop), and leaves to the interpreter what compiled code leaves to it.
type aotWalker struct {
	instrs []bytecode.Instr // as the compiler made them
	first  int              // the first instruction after the NOP that stands for RESUME
}

var (
	// aotWalkEvery makes walkers leave before every so many instructions; 0
	// is never.
	aotWalkEvery atomic.Int64
	aotWalkSteps atomic.Int64
	// aotWalkOps counts the instructions that walkers have performed, by
	// their operation.
	aotWalkOps [256]atomic.Int64
	// aotWalkHook is called before each instruction of a walker, unless it
	// is nil.
	aotWalkHook func(ts *ThreadState)
)

// aotWalkLeaves reports whether a walker leaves now.
func aotWalkLeaves() bool {
	n := aotWalkEvery.Load()
	return n != 0 && aotWalkSteps.Add(1)%n == 0
}

// The programs of all tests run in walkers with OROCHI_AOT_WALK=1, and with
// OROCHI_AOT_WALK=n for a larger n in walkers that leave before every n-th
// instruction. OROCHI_AOT_WALK_ONLY=x,y takes only code whose file name and
// qualified name, with a colon between them, contain x or y, and
// OROCHI_AOT_WALK_NOT=x,y leaves such code out, to find what goes wrong.
func init() {
	n, err := strconv.Atoi(os.Getenv("OROCHI_AOT_WALK"))
	if err != nil || n <= 0 {
		return
	}
	if n > 1 {
		aotWalkEvery.Store(int64(n))
	}
	only, not := os.Getenv("OROCHI_AOT_WALK_ONLY"), os.Getenv("OROCHI_AOT_WALK_NOT")
	matches := func(list string, co *PyCodeObject) bool {
		name := co.coFilename.goString() + ":" + co.coQualname.goString()
		return slices.ContainsFunc(strings.Split(list, ","), func(s string) bool { return strings.Contains(name, s) })
	}
	aotRegistry.n.Add(1) // so that _PyCode_New looks for compiled code
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		if only != "" && !matches(only, co) || not != "" && matches(not, co) {
			return nil
		}
		return aotWalk(co)
	}
}

// aotWalk returns the walker of co.
func aotWalk(co *PyCodeObject) *AOTFunc {
	w := &aotWalker{instrs: slices.Clone(co.code)}
	if co.coEntry == 1 {
		w.first = 1
	}
	f := &AOTFunc{Start: w.start}
	if n := aotNumParams(co); aotCanEnter(co, n) {
		f.Args = slices.Repeat([]AOTArg{AOTArgAny}, n)
		f.Entry = w.entry
	}
	for pc, in := range w.instrs {
		if in.Op != bytecode.OpJumpBackward {
			continue
		}
		header := int(in.A)
		i := slices.IndexFunc(f.Loops, func(l AOTLoop) bool { return l.Header == header })
		if i < 0 {
			i = len(f.Loops)
			f.Loops = append(f.Loops, AOTLoop{Header: header, Enter: func(ts *ThreadState, frame *AOTFrame) int {
				return w.run(ts, frame, header)
			}})
		}
		f.Loops[i].Back = append(f.Loops[i].Back, pc)
	}
	return f
}

func (w *aotWalker) start(ts *ThreadState, frame *AOTFrame) int { return w.run(ts, frame, w.first) }

func (w *aotWalker) entry(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
	if aotWalkLeaves() {
		return AOTRefused
	}
	frame := AOTPush(ts, fn)
	copy(frame.localsplus, args)
	AOTMakeCells(frame)
	if AOTBreaker(ts) {
		switch AOTDoPending(ts, frame, 0, 0) {
		case AOTPendingRaised:
			return AOTContinueError(ts, frame, 0)
		case AOTPendingLocals, AOTPendingBreaker:
			return AOTContinue(ts, frame, w.first)
		}
	}
	pc := w.run(ts, frame, w.first)
	if pc == AOTLoopRaised {
		return AOTContinueError(ts, frame, frame.instrPtr)
	}
	if in := w.instrs[pc]; in.Op == bytecode.OpReturn {
		v := frame.localsplus[in.A]
		AOTPop(ts, frame, pc)
		return v
	}
	return AOTContinue(ts, frame, pc)
}

// run performs the instructions of frame from the one at pc, and returns what
// a loop returns.
func (w *aotWalker) run(ts *ThreadState, frame *AOTFrame, pc int) int {
	regs := frame.localsplus
	for {
		if aotWalkLeaves() {
			return pc
		}
		if aotWalkHook != nil {
			aotWalkHook(ts)
		}
		in := &w.instrs[pc]
		aotWalkOps[in.Op].Add(1)
		frame.instrPtr = pc
		next := pc + 1
		switch in.Op {
		case bytecode.OpJump:
			pc = int(in.A)
			continue

		case bytecode.OpJumpBackward:
			if AOTBreaker(ts) {
				switch AOTDoPending(ts, frame, pc, 0) {
				case AOTPendingRaised:
					return AOTLoopRaised
				case AOTPendingLocals, AOTPendingBreaker:
					return int(in.A)
				}
			}
			pc = int(in.A)
			continue

		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
			truth := AOTTruth(ts, frame, pc, regs[in.A])
			if truth < 0 {
				return AOTLoopRaised
			}
			if (truth != 0) == (in.Op == bytecode.OpJumpIfTrue) {
				next = int(in.B)
			}

		case bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			if Is(regs[in.A], Py_None) == (in.Op == bytecode.OpJumpIfNone) {
				next = int(in.B)
			}

		case bytecode.OpForIter:
			v, raised := AOTIterNext(ts, frame, pc, regs[in.B])
			if raised {
				return AOTLoopRaised
			}
			if v.IsNULL() {
				next = int(in.C)
			} else {
				regs[in.A] = v
			}

		case bytecode.OpReturn, bytecode.OpYield, bytecode.OpSend, bytecode.OpCleanupThrow, bytecode.OpRaise,
			bytecode.OpReraise, bytecode.OpEndAsyncFor, bytecode.OpPushExcInfo, bytecode.OpPopExcept,
			bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch, bytecode.OpWithExceptStart:
			return pc

		default:
			if !AOTExec(ts, frame, pc) {
				return AOTLoopRaised
			}
		}
		if !AOTGoOn(ts, frame) {
			return next
		}
		pc = next
	}
}

// aotWalkFiles makes the code of the files that are called one of names run
// in walkers, which leave before every so many instructions when that is not
// 0, until the returned function is called.
func aotWalkFiles(every int, names ...string) (stop func()) {
	before, beforeEvery := aotTestCode, aotWalkEvery.Load()
	aotRegistry.n.Add(1)
	aotWalkEvery.Store(int64(every))
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		if file := filepath.Base(co.coFilename.goString()); slices.Contains(names, file) {
			return aotWalk(co)
		}
		return nil
	}
	return func() {
		aotTestCode = before
		aotWalkEvery.Store(beforeEvery)
		aotRegistry.n.Add(-1)
	}
}

// walkEvery are the numbers of instructions after which the walkers of the
// tests leave: never, and so that the interpreter and compiled code take
// turns in the same frames.
var walkEvery = []int{0, 2, 13}

// checkWalkedProgram compares the output of a program whose code runs in
// walkers with CPython's.
func checkWalkedProgram(t *testing.T, file string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runProgramCPython(t, cpython(t), file)
	for _, every := range walkEvery {
		stop := aotWalkFiles(every, filepath.Base(file), "<string>")
		gotOut, gotErr, gotStatus := runProgramOrochi(file)
		stop()
		if gotStatus != wantStatus {
			t.Errorf("leaving every %d: exit status %d, want %d", every, gotStatus, wantStatus)
		}
		if gotOut != wantOut {
			t.Errorf("leaving every %d: stdout differs:\n%s", every, lineDiff(gotOut, wantOut))
		}
		if gotErr != wantErr {
			t.Errorf("leaving every %d: stderr differs:\n%s", every, lineDiff(gotErr, wantErr))
		}
	}
}

// TestAOTWalk runs programs whose code of any kind is compiled: every
// operation on every pair of many objects, what a program sees of its frames,
// and the programs of testdata/programs. In the end each instruction that a
// compiler can emit has run in compiled code.
func TestAOTWalk(t *testing.T) {
	if os.Getenv("OROCHI_AOT_WALK") != "" {
		t.Skip("all code runs in walkers")
	}
	for i := range aotWalkOps {
		aotWalkOps[i].Store(0)
	}
	all := true
	walk := func(name, file string) {
		ran := false // not when CPython is missing or -run leaves it out
		t.Run(name, func(t *testing.T) {
			checkWalkedProgram(t, file)
			ran = true
		})
		all = all && ran
	}
	for _, name := range []string{"aot_operations", "aot_frames", "aot_init", "aot_signals"} {
		walk(name, filepath.Join("testdata", name+".py"))
	}
	// Tools that begin and end in the methods that the operations call: each
	// time that one begins, a walker leaves.
	contains := aotWalkOps[bytecode.OpIn].Load()
	walk("aot_tools", filepath.Join("testdata", "aot_tools.py"))
	if n := aotWalkOps[bytecode.OpIn].Load() - contains; all && n < 5000 {
		t.Errorf("aot_tools: walkers performed only %d tests of a container", n)
	} else {
		t.Logf("aot_tools: walkers performed %d tests of a container", n)
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil || len(files) == 0 {
		t.Fatal("no programs in testdata/programs", err)
	}
	for _, file := range files {
		if programDifferences[filepath.Base(file)] == "" {
			walk(strings.TrimSuffix(filepath.Base(file), ".py"), file)
		}
	}
	if t.Failed() || !all {
		return
	}
	// The interpreter's own forms of other instructions, which the compiler
	// does not emit, and those of handlers, which compiled code leaves to it.
	left := []bytecode.Op{
		bytecode.OpAddConst, bytecode.OpSubtractConst, bytecode.OpMultiplyConst, bytecode.OpGetItemConst,
		bytecode.OpLtConst, bytecode.OpLeConst, bytecode.OpEqConst, bytecode.OpNeConst, bytecode.OpGtConst, bytecode.OpGeConst,
		bytecode.OpCallPySimple, bytecode.OpCallLen, bytecode.OpCallNative,
		bytecode.OpPositive, // Intrinsic1
		bytecode.OpToBool, bytecode.OpEndAsyncFor, bytecode.OpCleanupThrow, bytecode.OpReraise, bytecode.OpPushExcInfo,
		bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch, bytecode.OpWithExceptStart,
	}
	for op := range bytecode.Op(bytecode.OpCount) {
		if ran := aotWalkOps[op].Load() != 0; ran == slices.Contains(left, op) {
			t.Errorf("%v: has run in compiled code: %v", op, ran)
		}
	}
}

// TestAOTWalkInterpreters runs a program in walkers in several interpreters at
// the same time.
func TestAOTWalkInterpreters(t *testing.T) {
	if os.Getenv("OROCHI_AOT_WALK") != "" {
		t.Skip("all code runs in walkers")
	}
	file := filepath.Join("testdata", "aot_frames.py")
	wantOut, wantErr, wantStatus := runProgramCPython(t, cpython(t), file)
	for _, every := range walkEvery[:2] {
		stop := aotWalkFiles(every, filepath.Base(file), "<string>")
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				if gotOut, gotErr, gotStatus := runProgramOrochi(file); gotOut != wantOut || gotErr != wantErr || gotStatus != wantStatus {
					t.Errorf("leaving every %d: exit status %d, want %d\n%s%s", every, gotStatus, wantStatus,
						lineDiff(gotOut, wantOut), lineDiff(gotErr, wantErr))
				}
			})
		}
		wg.Wait()
		stop()
	}
}
