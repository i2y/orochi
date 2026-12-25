package vm

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

// contextDone waits for c, a channel of Done.
func contextDone(t *testing.T, what string, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(time.Minute):
		t.Fatalf("%s: the context is not done", what)
	}
}

func contextWaits(t *testing.T, what string, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatalf("%s: the context is done: %v", what, ctx.Err())
	default:
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("%s: Err returned %v", what, err)
	}
}

func TestHostContext(t *testing.T) {
	type key struct{}
	home, end := context.WithCancel(context.Background())
	at := &hostHome{ctx: home}
	defer end()
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, 1))
	defer cancel()

	// The end of a call.
	ctx := newHostContext(parent, at)
	if ctx.Value(key{}) != 1 || ctx.Value("other") != nil {
		t.Error("the values are not the parent's")
	}
	if _, ok := ctx.Deadline(); ok {
		t.Error("a deadline")
	}
	contextWaits(t, "a new context", ctx)
	child, cancelChild := context.WithCancel(ctx)
	defer cancelChild()
	contextWaits(t, "a child", child)
	ran := make(chan struct{})
	context.AfterFunc(ctx, func() { close(ran) })
	stopped := context.AfterFunc(ctx, func() { t.Error("the function of AfterFunc that was stopped ran") })
	if !stopped() || stopped() {
		t.Error("the function that stops AfterFunc")
	}
	ctx.cancel(context.Canceled)
	contextDone(t, "cancelled", ctx.Done())
	contextDone(t, "the child of a cancelled one", child.Done())
	contextDone(t, "AfterFunc", ran)
	if ctx.Err() != context.Canceled || child.Err() != context.Canceled || context.Cause(ctx) != context.Canceled {
		t.Error("the errors", ctx.Err(), child.Err(), context.Cause(ctx))
	}
	ran = make(chan struct{})
	context.AfterFunc(ctx, func() { close(ran) })
	contextDone(t, "AfterFunc of one that is done", ran)

	// One whose Done nobody asked for.
	ctx = newHostContext(parent, at)
	ctx.cancel(context.Canceled)
	contextDone(t, "cancelled before Done", ctx.Done())

	// The end of the parent, whose error is kept.
	late, cancelLate := context.WithDeadline(parent, time.Now().Add(20*time.Millisecond))
	defer cancelLate()
	ctx, quiet := newHostContext(late, at), newHostContext(late, at)
	if _, ok := ctx.Deadline(); !ok {
		t.Error("no deadline")
	}
	contextDone(t, "the deadline", ctx.Done())
	if ctx.Err() != context.DeadlineExceeded || quiet.Err() != context.DeadlineExceeded {
		t.Error("the errors after the deadline", ctx.Err(), quiet.Err())
	}
	contextDone(t, "Done after the deadline", quiet.Done())
	ctx.cancel(context.Canceled)
	if ctx.Err() != context.DeadlineExceeded {
		t.Error("the error changed to", ctx.Err())
	}

	// The end of the interpreter.
	ctx, quiet = newHostContext(parent, at), newHostContext(context.Background(), at)
	contextWaits(t, "before the end", ctx)
	end()
	contextDone(t, "the end of the interpreter", ctx.Done())
	if !errors.Is(ctx.Err(), context.Canceled) || !errors.Is(quiet.Err(), context.Canceled) {
		t.Error("the errors at the end", ctx.Err(), quiet.Err())
	}
}

// leavingContext is a context that counts the functions of AfterFunc that wait.
type leavingContext struct {
	context.Context
	waits chan int
}

// Value hides the context from package context, which would add itself to it.
func (c leavingContext) Value(key any) any { return nil }

func (c leavingContext) AfterFunc(f func()) func() bool {
	c.waits <- 1
	stop := context.AfterFunc(c.Context, f)
	return func() bool {
		c.waits <- -1
		return stop()
	}
}

// TestHostContextForgotten checks that a context that nothing refers to leaves
// its parent, but not while somebody waits for its channel.
func TestHostContextForgotten(t *testing.T) {
	background, cancel := context.WithCancel(context.Background())
	defer cancel()
	parent := leavingContext{background, make(chan int, 10)}
	done := newHostContext(parent, &hostHome{ctx: context.Background()}).Done()
	if <-parent.waits != 1 {
		t.Fatal("the context does not watch its parent")
	}
	for range 5 {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("the context that was waited for ended")
	case n := <-parent.waits:
		t.Fatal("the context that was waited for left its parent", n)
	default:
	}
	cancel()
	contextDone(t, "the channel of a context that nothing refers to", done)

	background, cancel = context.WithCancel(context.Background())
	defer cancel()
	parent.Context = background
	newHostContext(parent, &hostHome{ctx: context.Background()}).Done()
	<-parent.waits
	for deadline := time.Now().Add(time.Minute); ; {
		runtime.GC()
		select {
		case <-parent.waits:
			return
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the context did not leave its parent")
		}
	}
}
