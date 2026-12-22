package vm

import (
	"slices"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestAOTUseDirect checks when a frameless function that compiled code with a
// frame calls, and that stops each time, goes out of use: the loop of calls(n)
// calls the frameless code of f, which stops at its first instruction. What the
// loop saves between two stops is the time that the clock says.
func TestAOTUseDirect(t *testing.T) {
	for _, tt := range []struct {
		name string
		tick time.Duration // between the end of a stop and the next one
		off  bool
	}{
		{"loses", 1, true},
		{"pays", 50, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const slot = 5300 // past those of functions that other tests register
			f := &AOTFunc{Path: "x", Qualname: "f", slot: slot}
			k := &AOTClosure{Path: "x", slot: slot, Globals: []*AOTGlobal{{Kind: AOTGlobalFunc, Path: "x", Name: "f", Func: f, slot: slot}}}
			direct := 0 // the calls of f by compiled code
			loop := func(co *PyCodeObject) []AOTLoop {
				back := slices.IndexFunc(co.code, func(in bytecode.Instr) bool { return in.Op == bytecode.OpJumpBackward })
				header := int(co.code[back].A)
				next := co.code[header]
				call := header + slices.IndexFunc(co.code[header:], func(in bytecode.Instr) bool { return in.Op == bytecode.OpCall })
				return []AOTLoop{{Header: header, Back: []int{back}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
					regs := frame.localsplus
					i, step, n, ok := AOTRangeIterFields(regs[next.B])
					if !ok || !AOTCheckFrame(ts, frame, k) {
						return AOTLoopRefused
					}
					for ; n > 0; n-- {
						regs[next.A] = MakeInt(i)
						i += step
						AOTSetRangeIterFields(regs[next.B], i, n-1)
						if !AOTCheckFrame(ts, frame, k) {
							return header + 1
						}
						direct++
						AOTBefore(ts, f, 1).Value(0, regs[next.A])
						frame.instrPtr = call
						if AOTMaterialize(ts, nil).IsNULL() {
							return AOTLoopRaised
						}
					}
					return back + 1
				}}}
			}
			u := newUseTest(t, "none", &AOTFunc{})
			u.tick = tt.tick
			aotTestCode = func(co *PyCodeObject) *AOTFunc {
				switch co.coQualname.goString() {
				case "f":
					return f
				case "calls":
					return &AOTFunc{Path: "x", Qualname: "calls", Loops: loop(co)}
				}
				return nil
			}
			env := aotEnvOf(u.ts)
			env.funcs, env.globals, env.closures = growTo(env.funcs, slot+1), growTo(env.globals, slot+1), growTo(env.closures, slot+1)
			u.run(aotBenchSource)
			calls := func(n string) int {
				before := direct
				u.call("calls("+n+")", "None")
				return direct - before
			}
			co, fco := u.code("calls"), u.code("f")
			on := func() bool { return !aotDirectOff(fco) && !co.coAOTState.loops[0].use.off }

			if n := calls("101"); n != 100 || !on() {
				t.Fatalf("%d direct calls, want 100; on: %v", n, on())
			}
			n := calls("2000")
			if !tt.off {
				if n != 1999 || !on() || env.timed != 0 {
					t.Fatalf("%d direct calls, want 1999; on: %v; %d timed", n, on(), env.timed)
				}
				return
			}
			// The stops are counted until the clock is read twice, and then
			// timed. The loop, whose names do not hold any more, goes off too.
			if want := int(2*aotUseCount+aotUseSamples) - 100; n != want || !aotDirectOff(fco) || on() || env.timed != 0 {
				t.Fatalf("%d direct calls, want %d; f off: %v; loop off: %v; %d timed", n, want, aotDirectOff(fco), co.coAOTState.loops[0].use.off, env.timed)
			}
			if n := calls("2000"); n != 0 {
				t.Fatalf("%d direct calls of a function that is off", n)
			}
			wait := time.Duration(aotUseWait)
			for range 3 {
				u.sweep(wait * 9 / 10)
				if n := calls("1000"); n != 0 || on() {
					t.Fatalf("%d direct calls after %v of %v", n, wait*9/10, wait)
				}
				u.sweep(wait / 5)
				if !on() || env.timed != 1 {
					t.Fatalf("off after %v; %d timed", wait, env.timed)
				}
				// The first stop of the try has no time before it.
				if n := calls("1000"); n != int(aotUseSamples)+1 || on() || env.timed != 0 {
					t.Fatalf("%d direct calls in the try, want %d; on: %v; %d timed", n, aotUseSamples+1, on(), env.timed)
				}
				wait *= 2
			}
			// When the code pays, it stays.
			u.sweep(wait * 2)
			u.tick = 50
			if n := calls("1000"); n != 999 || !on() {
				t.Fatalf("%d direct calls of code that pays again; on: %v", n, on())
			}
		})
	}
}
