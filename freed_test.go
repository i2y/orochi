//go:build (darwin || linux) && !orochi_nosqlite && !orochi_nossl

package orochi

import (
	"context"
	"errors"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/i2y/orochi/internal/vm"
)

// TestInterpretersAreFreed checks that nothing of the process keeps an
// interpreter in memory after its Close, whatever modules its code imported
// and also when the end of a ctx interrupted its Run and its Close: a host
// may make any number of them, one after the other.
func TestInterpretersAreFreed(t *testing.T) {
	const modules = `
import _lsprof, abc, array, compression.zstd, csv, functools, io, logging, lzma, os, pyexpat, queue, random, select, signal, socket
import sqlite3, ssl, struct, sys, threading, time, traceback, xml.etree.ElementTree, zlib
class Base(abc.ABC): pass
class Mine(Base): held = (socket.error, sqlite3.Error, struct.error, zlib.error)
os.register_at_fork(after_in_child=Mine)
csv.register_dialect('mine', delimiter=';')
sqlite3.register_adapter(Mine, str)
signal.getsignal(signal.SIGINT)
poll = select.poll()
`
	for _, test := range []struct {
		name, src   string
		interrupted bool
	}{
		{"empty", "pass", false},
		{"threading", "import threading", false},
		{"subprocess", "import queue, subprocess", false},
		{"modules", modules, false},
		{"interrupted", "import threading, traceback\nwhile True: pass", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			const made = 20
			var interps []weak.Pointer[vm.Interpreter]
			for range made {
				interps = append(interps, runAndClose(t, test.src, test.interrupted))
			}
			alive := 0
			for range 50 {
				runtime.GC()
				alive = 0
				for _, w := range interps {
					if w.Value() != nil {
						alive++
					}
				}
				if alive == 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			// The stack of a goroutine of the test may still hold one.
			if alive > 2 {
				t.Errorf("%d of %d interpreters are still in memory after their Close", alive, made)
			}
		})
	}
}

// runAndClose runs src in an interpreter and closes it. With interrupted
// the end of a ctx interrupts both.
func runAndClose(t *testing.T, src string, interrupted bool) weak.Pointer[vm.Interpreter] {
	t.Helper()
	it := startTestInterpreter(t, nil)
	w := weak.Make(it.vmInterp)
	if !interrupted {
		if err := it.Exec(context.Background(), src); err != nil {
			t.Fatal(tracebackOf(err))
		}
		closeTestInterpreter(t, it)
		return w
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := it.Exec(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Exec: %v, want the end of its ctx", err)
	}
	if err := it.closeContext(ctx, 0); err != nil {
		t.Fatal(err)
	}
	return w
}

// TestInterpretersAreFreedWhileOthersStart checks that the next collections free
// the interpreters that a host has closed also when another one starts during
// each of them: when a weak pointer is read while Go marks the heap, it keeps
// what it points to. The host has data of its own, which take a while to mark.
func TestInterpretersAreFreedWhileOthersStart(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // no other collections
	type node struct {
		next *node
		data [3]int
	}
	var data *node
	for range 1 << 20 {
		data = &node{next: data}
	}
	const made = 40
	var freed atomic.Int64
	var most int64
	for i := range int64(made) {
		collected := make(chan struct{})
		go func() {
			runtime.GC()
			close(collected)
		}()
		it := startTestInterpreter(t, nil)
		runtime.AddCleanup(it.vmInterp, func(int) { freed.Add(1) }, 0)
		if err := it.Exec(context.Background(), "x = 1"); err != nil {
			t.Fatal(tracebackOf(err))
		}
		closeTestInterpreter(t, it)
		<-collected
		waitGoFinalizers(t)
		most = max(most, i+1-freed.Load())
	}
	runtime.KeepAlive(data)
	if most > made/4 { // 1 to 3: a closed one goes with the second collection
		t.Errorf("%d of %d closed interpreters were in memory at once", most, made)
	}
}
