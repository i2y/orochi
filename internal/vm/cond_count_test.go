package vm

import "testing"

// TestCondCount checks that a condition counts its waiters: PyCOND_SIGNAL looks at the
// number alone when there are none.
func TestCondCount(t *testing.T) {
	var cond PyCOND_T
	check := func(want int) {
		t.Helper()
		if n := int(cond.n.Load()); n != want || len(cond.waiters) != want {
			t.Fatalf("n is %d with %d waiters, want %d", n, len(cond.waiters), want)
		}
	}
	signaled := func(w *condWaiter) bool { return len(w.ch) == 1 }
	PyCOND_SIGNAL(&cond)
	PyCOND_BROADCAST(&cond)
	check(0)
	var w [6]*condWaiter
	for i := range w {
		if i == 5 {
			cond.place = placeFirst
		}
		w[i] = cond.enqueue()
		check(i + 1)
	}
	PyCOND_SIGNAL(&cond)
	if !signaled(w[5]) && !signaled(w[0]) {
		t.Error("the signal woke nobody")
	}
	check(5)
	if !cond.remove(w[2]) || cond.remove(w[2]) {
		t.Error("a waiter is removed once")
	}
	check(4)
	PyCOND_BROADCAST(&cond)
	check(0)
	if cond.remove(w[3]) || !signaled(w[3]) || signaled(w[2]) {
		t.Error("the broadcast wakes those that wait")
	}
	w[0] = cond.enqueue()
	check(1)
	PyCOND_SIGNAL(&cond)
	check(0)
	if !signaled(w[0]) {
		t.Error("the last signal woke nobody")
	}
}
