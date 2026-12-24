//go:build darwin || linux

package vm

import (
	"context"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// TestLongWorkInterrupted: the cancellation of a Run ends the operations on
// large ints at the first check and at a later one: they check again and again.
// A check is a step of the budget of the Run, whose end cancels it.
func TestLongWorkInterrupted(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	x, y, m := randomNat(r, 4<<20), randomNat(r, 4<<20), randomNat(r, 20000)
	small := randomNat(r, 1)
	digits := strings.Repeat("1234567890", 3<<20)
	for name, f := range map[string]func(w *longWork){
		"mul":        func(w *longWork) { w.mul(x, y) },
		"square":     func(w *longWork) { w.mul(x, x) },
		"quoRem":     func(w *longWork) { w.quoRem(x, m) },
		"pow":        func(w *longWork) { w.pow(small, big.NewInt(1<<22), 1<<28) },
		"powMod":     func(w *longWork) { w.powMod(m, m, m) },
		"powMod_1":   func(w *longWork) { w.powMod(small, x, new(big.Int).SetBit(small, 0, 1)) },
		"gcd":        func(w *longWork) { w.gcd(x, y, false) },
		"modInverse": func(w *longWork) { w.modInverse(x, y) },
		"decimal":    func(w *longWork) { w.decimal(x) },
		"parse":      func(w *longWork) { w.parse(digits, 10) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, checks := range []int64{1, 9} {
				ts, _ := newCancelTest(t)
				before := PyThreadState_Steps(ts)
				if !PyThreadState_SetMaxSteps(ts, checks, nil) {
					t.Fatal("the budget is refused")
				}
				w := &longWork{ts: ts}
				start := time.Now()
				f(w)
				d, steps := time.Since(start), PyThreadState_Steps(ts)-before
				if !w.failed || PyErr_Occurred(ts) == nil {
					t.Errorf("the operation ended after %d checks without the interrupt", steps)
				}
				t.Logf("%d checks: %v, %d steps", checks, d, steps)
				PyErr_Clear(ts)
			}
		})
	}
}

// TestLongWorkInterruptedAnywhere: an operation that the cancellation ends at
// any place fails, or returns its result.
func TestLongWorkInterruptedAnywhere(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	x, y, m := randomNat(r, 20000), randomNat(r, 20000), randomNat(r, 3000)
	digits := x.Text(10)
	text := func(z *big.Int) string {
		if z == nil {
			return "none"
		}
		return z.Text(16)
	}
	for name, f := range map[string]func(w *longWork) string{
		"mul": func(w *longWork) string { return text(w.mul(x, y)) },
		"quoRem": func(w *longWork) string {
			q, r := w.quoRem(x, m)
			return text(q) + " " + text(r)
		},
		"pow":        func(w *longWork) string { return text(w.pow(m, big.NewInt(9), 1<<28)) },
		"powMod":     func(w *longWork) string { return text(w.powMod(x, big.NewInt(1<<40+5), m)) },
		"gcd":        func(w *longWork) string { g, _ := w.gcd(m, y, false); return text(g) },
		"modInverse": func(w *longWork) string { return text(w.modInverse(y, m)) },
		"decimal":    func(w *longWork) string { return w.decimal(x) },
		"parse":      func(w *longWork) string { return text(w.parse(digits, 10)) },
	} {
		t.Run(name, func(t *testing.T) {
			ts := newInitializedThreadState(t)
			start := time.Now()
			want := f(&longWork{ts: ts})
			took := time.Since(start)
			failed := 0
			for range 20 {
				ctx, cancel := context.WithCancel(context.Background())
				PyThreadState_WatchContext(ts, ctx, 100*time.Millisecond)
				timer := time.AfterFunc(time.Duration(r.Int64N(int64(took))), cancel)
				w := &longWork{ts: ts}
				if got := f(w); w.failed {
					failed++
				} else if got != want {
					t.Error("the operation has another result")
				}
				timer.Stop()
				PyErr_Clear(ts)
				cancel()
				PyThreadState_Cancellation(ts).Release()
				PyThreadState_UnwatchContext(ts)
			}
			t.Logf("%v, %d of 20 failed", took, failed)
		})
	}
}
