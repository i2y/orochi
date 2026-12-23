package greenlet_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// TestStepsOverSwitch: a switch takes the budget of the Run along. The greenlets
// count together, each in calls, new objects and generators, and the budget stops
// the one that takes the step past it, at the place where v0.13.0 stops it.
func TestStepsOverSwitch(t *testing.T) {
	h := newHost(t, orochi.Options{CancelGrace: time.Minute})
	defer h.it.Close()
	if err := h.it.Exec(context.Background(), `
import greenlet, host
def plain(a): return a
class C:
    def __init__(self, a): self.a = a
    @property
    def p(self): return self.a
def items(n):
    for i in range(n): yield plain(i)
def work(name, n):
    global place
    i = x = 0
    try:
        while i < n:
            i += 1
            x += plain(i) + C(i).a + C(i).p
            for y in items(2): x += y
            if i % 3 == 0: others[name].switch()
    except KeyboardInterrupt as e:
        if place == 'main':
            tb = e.__traceback__
            while tb.tb_next: tb = tb.tb_next
            place = f'{name} {i} {x} {tb.tb_frame.f_code.co_name} {tb.tb_lineno} {tb.tb_lasti}'
        raise
def run(n):
    global place, others
    place = 'main'
    a, b, c = gs = [greenlet.greenlet(lambda name=name: work(name, n)) for name in 'abc']
    others = {'a': b, 'b': c, 'c': greenlet.getcurrent()}
    while any(not g.dead for g in gs):
        for g in gs: g.switch()
`); err != nil {
		t.Fatal(err)
	}
	// check runs the program with 60 budgets from first on, 7 steps apart, which end in
	// each of the greenlets.
	check := func(when string, first int64, n int, want string) {
		t.Helper()
		var places []string
		for budget := first; budget < first+60*7; budget += 7 {
			err := h.it.Run(context.Background(), func(th *orochi.Thread) error {
				th.SetMaxSteps(budget)
				return th.Exec(fmt.Sprintf("run(%d)", n))
			})
			if !errors.Is(err, orochi.ErrMaxSteps) {
				t.Fatalf("a budget of %d: the error is %v", budget, err)
			}
			if err := h.it.Exec(context.Background(), "host.log(place)"); err != nil {
				t.Fatal(err)
			}
			places = append(places, h.takeLog())
		}
		all := "\n" + strings.Join(places, "\n")
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(all)))[:16]; got != want {
			t.Errorf("the places %s have the digest %s, want %s:%s", when, got, want, all)
		}
		for _, name := range []string{"a", "b", "c"} {
			if !strings.Contains(all, "\n"+name+" ") {
				t.Errorf("%s: no budget ended in the greenlet %s", when, name)
			}
		}
	}
	check("in new code", 20, 30, "2b5eedf8193c5bf4")
	if err := h.it.Run(context.Background(), func(th *orochi.Thread) error {
		if err := th.Exec("run(2000)"); err != nil {
			return err
		}
		if n := th.Steps(); n != 0 {
			t.Errorf("a Run without a budget took %d steps", n)
		}
		th.SetMaxSteps(1 << 40)
		err := th.Exec("run(2000)")
		if got, want := th.Steps(), int64(87356); got != want {
			t.Errorf("%d steps in all, want %d", got, want)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("in hot code", 20000, 2000, "39fe3fe1180f8862")
}
