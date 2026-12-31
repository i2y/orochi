//go:build framestress && regcheck

package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// The regcheck build compares what the evaluation loops do to the registers of a
// frame with bytecode.RegEffects, the table from which the liveness of registers, the
// sweeps, the jumps of a trace function and orochi-compile know it. A mistake there, or
// an operation that touches another register than its row says, ends the process with
// the instruction and the place in the Go code.
//
// tools/regcheck.sh makes the build: with the tags framestress, whose hook runs at each
// dispatch, and regcheck, and with copies of the sources in which each access to regs
// calls regcheckAt, regcheckStore or regcheckRun (tools/regcheckgen). Two things are
// checked. Each access must be to a register that the running instruction, or one that
// is fused with it, reads or writes. And at the next dispatch in the frame, all
// registers but those that the instruction writes must be what they were, whoever wrote
// to them, unless a value ended that nothing reads again.
//
// Not checked are frames with events (a trace function can jump), the code of programs
// that run compiled code, and registers from the 512th on.

// regcheckBuild reports whether this binary checks the registers.
const regcheckBuild = true

type regcheckMode int

const (
	regcheckRead regcheckMode = iota
	regcheckWrite
	regcheckAny // the address is taken, or a slice
)

// regcheckMost is how many registers of a frame are checked.
const regcheckMost = 512

type regcheckMask [regcheckMost / 64]uint64

func (m *regcheckMask) set(r int32) {
	if r >= 0 && r < regcheckMost {
		m[r>>6] |= 1 << (r & 63)
	}
}

func (m *regcheckMask) has(r int) bool {
	return r >= regcheckMost || m[r>>6]&(1<<(r&63)) != 0
}

// regcheckEffects is what an instruction and those that are fused with it do.
type regcheckEffects struct {
	op            bytecode.Op // that of the instruction, which specializing changes
	ends          bool        // the frame can end
	reads, writes regcheckMask
	window        regcheckMask // the callable and the arguments of a call, which may use their places
	handlers      []regcheckHandler
}

// regcheckHandler is a handler of an instruction, and what the first operations there
// write, of which some run without a dispatch.
type regcheckHandler struct {
	target int
	writes regcheckMask
}

// regcheckHandlerRun is how many operations of a handler can have run at the first
// dispatch there.
const regcheckHandlerRun = 2

// regcheckValue is a register without a reference to its object: the checker must keep
// none alive.
type regcheckValue struct {
	n uint64
	o uintptr
}

func regcheckValueOf(v Value) regcheckValue {
	return regcheckValue{v.N, uintptr(unsafe.Pointer(v.O))}
}

// regcheckFrame is what the checker knows of a frame.
type regcheckFrame struct {
	code  weak.Pointer[PyCodeObject]
	pc    int
	eff   *regcheckEffects // nil when the instruction is not checked
	saved []regcheckValue  // the registers when it was dispatched
	wrote regcheckMask     // the registers that it has written since
}

// regcheckState is the state of a thread. A frame is known by the address of its
// registers.
type regcheckState struct {
	frames map[uintptr]*regcheckFrame
	base   uintptr // of the frame dispatched last
	frame  *regcheckFrame
}

// regcheckCode is the state of a code object.
type regcheckCode struct {
	once    sync.Once
	self    weak.Pointer[PyCodeObject]
	effects []atomic.Pointer[regcheckEffects]
}

var (
	// regcheckNew has the addresses of the registers of the frames that have not run
	// yet, and regcheckOutside the values that others put into registers (regcheckStored).
	regcheckNew      sync.Map
	regcheckNewCount atomic.Int64
	regcheckOutside  sync.Map

	// regcheckBroken is a row of the table that the checker takes for empty, such as
	// "Add:r" or "Add:w", for the test of the checker.
	regcheckBroken string
	// regcheckFail is called with each difference. OROCHI_REGCHECK_OUT names a file to
	// which each kind of difference is added once, and the program goes on.
	regcheckFail = func(report string) { panic("regcheck: " + report) }
	regcheckSeen sync.Map
)

func init() {
	name := os.Getenv("OROCHI_REGCHECK_OUT")
	if name == "" {
		return
	}
	var mu sync.Mutex
	regcheckFail = func(report string) {
		kind, _, _ := strings.Cut(report, " | ")
		if _, old := regcheckSeen.LoadOrStore(kind, true); old {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(report + "\n")
			f.Close()
		}
	}
}

// regcheckCodeOf returns the state of code.
func regcheckCodeOf(code *PyCodeObject) *regcheckCode {
	rc := &code.coRegcheck
	rc.once.Do(func() {
		rc.self = weak.Make(code)
		rc.effects = make([]atomic.Pointer[regcheckEffects], len(code.code))
	})
	return rc
}

// regcheckEffectsOf returns the effects of the instruction at pc of code.
func regcheckEffectsOf(code *PyCodeObject, instrs []bytecode.Instr, pc int) *regcheckEffects {
	rc := regcheckCodeOf(code)
	if e := rc.effects[pc].Load(); e != nil && e.op == instrs[pc].Op {
		return e
	}
	e := &regcheckEffects{op: instrs[pc].Op}
	add := func(q int, reads, writes *regcheckMask) {
		if q >= len(instrs) {
			return
		}
		r, w := bytecode.RegEffects(nil, instrs[q])
		if name, what, ok := strings.Cut(regcheckBroken, ":"); ok && instrs[q].Op.Base().String() == name {
			if what == "w" {
				w = nil
			} else {
				r = nil
			}
		}
		for _, x := range r {
			if reads != nil {
				reads.set(x)
			}
		}
		for _, x := range w {
			writes.set(x)
		}
	}
	more := 0 // instructions that run with the one before without a flag
	for q := pc; q < len(instrs); q++ {
		in := instrs[q]
		add(q, &e.reads, &e.writes)
		switch op := in.Op.Base(); op {
		case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
			e.ends = true
		case bytecode.OpCall, bytecode.OpCallKw:
			for r := in.B; r < in.B+in.C+3; r++ {
				e.window.set(r)
			}
		case bytecode.OpCallEx:
			for r := in.B; r < in.B+4; r++ {
				e.window.set(r)
			}
		case bytecode.OpSend:
			// The receiver can change its form (anextResume), and END_SEND runs when
			// it has ended.
			e.writes.set(in.B)
			add(int(in.C), &e.reads, &e.writes)
		case bytecode.OpBuildMap:
			if in.Flags&bytecode.InstrFlagStarStarCall != 0 {
				more = max(more, 3) // up to the call
			}
		case bytecode.OpCheckFast, bytecode.OpForIter, bytecode.OpGetIter:
			more = max(more, 1)
		case bytecode.OpIntrinsic1:
			if in.C == INTRINSIC_ASYNC_GEN_WRAP {
				more = max(more, 1) // with its YIELD_VALUE
			}
		}
		if in.Flags&(bytecode.InstrFlagFusedNext|bytecode.InstrFlagFusedBranch|bytecode.InstrFlagFusedCall) != 0 {
			continue
		}
		if more == 0 {
			break
		}
		more--
	}
	for _, h := range code.coExceptiontable {
		if int(h.Start) <= pc && pc < int(h.End) {
			handler := regcheckHandler{target: int(h.Target)}
			handler.writes.set(h.Reg)
			if h.Lasti {
				handler.writes.set(h.Reg + 1)
			}
			for q := range regcheckHandlerRun {
				add(int(h.Target)+q, nil, &handler.writes)
			}
			e.handlers = append(e.handlers, handler)
		}
	}
	rc.effects[pc].Store(e)
	return e
}

// regcheckReport reports a difference at the register r of the instruction at pc. An
// access is reported with its place in the Go code.
func regcheckReport(kind string, access bool, code *PyCodeObject, pc, r int, more string) {
	in := code.code[pc]
	operand := "register"
	for _, o := range []struct {
		name string
		reg  int32
	}{{"A", in.A}, {"B", in.B}, {"C", in.C}, {"C>>16", in.C >> 16}} {
		if d := r - int(o.reg); d >= 0 && d < 4 {
			operand = fmt.Sprintf("%s+%d", o.name, d)
			break
		}
	}
	where := ""
	if access {
		pcs := make([]uintptr, 8)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
		f, more := frames.Next()
		for more && filepath.Base(f.File) == "regcheck_on.go" {
			f, more = frames.Next()
		}
		where = fmt.Sprintf(" at %s:%d", filepath.Base(f.File), f.Line)
	}
	regcheckFail(fmt.Sprintf("%s: %s %s%s | register %d of %d (%d variables), instruction %d of %s: %v%s",
		kind, in.Op, operand, where, r, code.coFramesize, code.coNlocalsplus, pc, code.coQualname.goString(), in, more))
}

// regcheckNewFrame notes that frame begins: its registers are those of an ended one.
func regcheckNewFrame(frame *_PyInterpreterFrame) {
	if len(frame.localsplus) > 0 {
		if _, old := regcheckNew.Swap(uintptr(unsafe.Pointer(unsafe.SliceData(frame.localsplus))), true); !old {
			regcheckNewCount.Add(1)
		}
	}
}

// regcheckIsNew reports whether the frame with the registers at base has not run yet.
func regcheckIsNew(base uintptr) bool {
	if regcheckNewCount.Load() == 0 {
		return false
	}
	_, isNew := regcheckNew.Load(base)
	return isNew
}

// regcheckStored notes that code that is not of the frame changed the register r, as
// f_locals does.
func regcheckStored(r *Value) {
	regcheckOutside.Store(uintptr(unsafe.Pointer(r)), regcheckValueOf(*r))
}

// regcheckDispatch checks what the last instruction of the frame did, and notes the
// registers for the one at pc.
func regcheckDispatch(ts *ThreadState, code *PyCodeObject, instrs []bytecode.Instr, regs []Value, pc int) {
	st := &ts.regcheck
	base := uintptr(unsafe.Pointer(unsafe.SliceData(regs)))
	f := st.frame
	if f == nil || base != st.base {
		f = st.frames[base]
	}
	if regcheckIsNew(base) {
		regcheckNew.Delete(base)
		regcheckNewCount.Add(-1)
		if f != nil {
			f.eff = nil
		}
	}
	if f == nil {
		if st.frames == nil || len(st.frames) > 4096 {
			st.frames = map[uintptr]*regcheckFrame{}
		}
		f = &regcheckFrame{}
		st.frames[base] = f
	}
	regs = regs[:min(len(regs), regcheckMost)]
	// The trace function can jump away from an instruction that has events.
	checked := instrs[pc].Op.Base() < bytecode.Op(bytecode.OpCount) && ts.interp.aotEnv == nil && !ts.monitoringActive &&
		(code.codeRare == nil || code.coMonitoring == nil)
	self := regcheckCodeOf(code).self
	if f.code == self && f.eff != nil && checked && len(f.saved) == len(regs) {
		regcheckCompare(f, code, regs, pc)
	}
	f.code, f.pc, f.eff, f.wrote = self, pc, nil, regcheckMask{}
	f.saved = f.saved[:0]
	if checked {
		f.eff = regcheckEffectsOf(code, instrs, pc)
		for _, v := range regs {
			f.saved = append(f.saved, regcheckValueOf(v))
		}
		if f.eff.ends {
			delete(st.frames, base) // f is still the frame dispatched last
		}
	}
	st.base, st.frame = base, f
}

// regcheckCompare compares the registers of f at the dispatch of pc with those at the
// one before.
func regcheckCompare(f *regcheckFrame, code *PyCodeObject, regs []Value, pc int) {
	var caught *regcheckMask
	for i := range f.eff.handlers {
		if h := &f.eff.handlers[i]; h.target <= pc && pc <= h.target+regcheckHandlerRun {
			caught = &h.writes
			break
		}
	}
	for i, v := range regs {
		is := regcheckValueOf(v)
		if was := f.saved[i]; was == is || was.o == 0 && is.o == 0 || f.eff.writes.has(i) || f.eff.window.has(i) || caught != nil && caught.has(i) {
			continue
		}
		if o, ok := regcheckOutside.LoadAndDelete(uintptr(unsafe.Pointer(&regs[i]))); ok && o.(regcheckValue) == is {
			continue
		}
		live := regcheckLive(code, pc, i)
		if !live && (v.IsNULL() || v.O == framestressPoisonValue().O) {
			continue // a sweep, or the end of a value that nothing reads again
		}
		kind := "a register that is not written has changed"
		if live {
			kind += ", and is read again"
		}
		what := "nothing"
		if v.O == framestressPoisonValue().O {
			what = "poison"
		} else if !v.IsNULL() {
			what = Py_TYPE(v).TpName
		}
		regcheckReport(kind, false, code, f.pc, i, fmt.Sprintf("; at instruction %d it has %s", pc, what))
	}
}

// regcheckLive reports whether the register r can be read at pc before it is written.
// A variable always can.
func regcheckLive(code *PyCodeObject, pc, r int) bool {
	if r < code.coNlocalsplus {
		return true
	}
	if !code.livenessTooLarge() && pc < len(code.code) {
		// The outputs of the instruction count as live there.
		reads, writes := bytecode.RegEffects(nil, code.code[pc])
		if slices.Contains(writes, int32(r)) && !slices.Contains(reads, int32(r)) {
			return false
		}
	}
	live := code.liveInRegisters()
	return pc < len(live) && r/64 < len(live[pc]) && live[pc][r/64]&(1<<(r&63)) != 0
}

// regcheckAccess checks the access of a loop to the register i.
func regcheckAccess(ts *ThreadState, regs []Value, i int, mode regcheckMode) {
	st := &ts.regcheck
	f := st.frame
	if f == nil || f.eff == nil || uintptr(unsafe.Pointer(unsafe.SliceData(regs))) != st.base || regcheckIsNew(st.base) {
		return // the registers of a frame that begins or goes on
	}
	if i < 0 || i >= len(regs) {
		regcheckReport("an access outside the frame", true, f.code.Value(), f.pc, i, "")
		return
	}
	reads, writes := f.eff.reads.has(i), f.eff.writes.has(i)
	if f.eff.window.has(i) && (reads || mode == regcheckWrite) {
		return
	}
	if mode != regcheckRead {
		if writes {
			f.wrote.set(int32(i))
			return
		}
		for j := range f.eff.handlers {
			if f.eff.handlers[j].writes.has(i) {
				return
			}
		}
	}
	if mode != regcheckWrite && (reads || f.wrote.has(i)) {
		return
	}
	code := f.code.Value() // of a frame that runs
	op := f.eff.op.Base()
	if mode == regcheckWrite {
		if op == bytecode.OpYield && !regcheckLive(code, f.pc+1, i) {
			return // the end of a value that is dead while the generator waits
		}
		if !reads && !regcheckLive(code, f.pc, i) {
			return // the end of a value; another one is found at the next dispatch
		}
		regcheckReport("a write that is not in the table", true, code, f.pc, i, "")
		return
	}
	if op == bytecode.OpGetIter && f.pc > 0 && iterFillsList(code, f.pc) && int(code.code[f.pc-1].A) == i {
		return // the list of a comprehension, to which GET_ITER gives room
	}
	regcheckReport("a read that is not in the table", true, code, f.pc, i, "")
}

// regcheckAt returns the address of regs[i], for the access that mode says.
func regcheckAt(ts *ThreadState, regs []Value, i int, mode regcheckMode) *Value {
	regcheckAccess(ts, regs, i, mode)
	return &regs[i]
}

// regcheckStore is regs[i] = v.
func regcheckStore(ts *ThreadState, regs []Value, i int, v Value) {
	regcheckAccess(ts, regs, i, regcheckWrite)
	regs[i] = v
}

// regcheckRun returns regs[from:to:limit].
func regcheckRun(ts *ThreadState, regs []Value, from, to, limit int) []Value {
	for i := from; i < to; i++ {
		regcheckAccess(ts, regs, i, regcheckAny)
	}
	return regs[from:to:limit]
}
