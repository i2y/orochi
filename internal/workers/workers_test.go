package workers

import (
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
)

// panicOf returns what f panics with.
func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

func panics(v any) { panic(v) }

// TestGroup checks that Wait waits for all goroutines, and then panics once
// with the panic of one of them, also through a second Group.
func TestGroup(t *testing.T) {
	var g Group
	var ended atomic.Int64
	for range 10 {
		g.Go(func() { ended.Add(1) })
	}
	if r := panicOf(g.Wait); r != nil || ended.Load() != 10 {
		t.Errorf("%v, %d goroutines have ended, want 10", r, ended.Load())
	}

	start := make(chan struct{})
	for i := range 10 {
		g.Go(func() {
			<-start
			defer ended.Add(1)
			if i%2 == 0 {
				var inner Group
				inner.Go(func() { panics(io.ErrNoProgress) })
				inner.Wait()
			}
		})
	}
	close(start)
	p, _ := panicOf(g.Wait).(*Panic)
	if p == nil || p.Value != io.ErrNoProgress || !errors.Is(p, io.ErrNoProgress) || !strings.Contains(p.Error(), "workers.panics") {
		t.Errorf("Wait panics with %v", p)
	}
	if ended.Load() != 20 {
		t.Errorf("%d goroutines have ended, want 20", ended.Load())
	}
	if r := panicOf(g.Wait); r != nil {
		t.Errorf("the second Wait panics with %v", r)
	}
}
