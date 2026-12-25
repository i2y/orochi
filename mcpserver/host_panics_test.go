package mcpserver

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// PanicOfHost panics with value. It is in the package mcpserver_test, as a panic of this one
// in the code of a session is a mistake of orochi's.
var PanicOfHost func(value any)

type readerPanics struct{ io.Reader }

func (r readerPanics) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		panic("mine")
	}
	return n, err
}

type writerPanics struct{ io.Writer }

func (w writerPanics) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "41") {
		panic("mine")
	}
	return w.Writer.Write(p)
}

// blockedInput gives its text and then waits, and is at its end when the test is.
type blockedInput struct {
	io.Reader
	ends chan struct{}
}

func (r blockedInput) Read(p []byte) (int, error) {
	if n, err := r.Reader.Read(p); err != io.EOF {
		return n, err
	}
	<-r.ends
	return 0, io.EOF
}

// TestHostPanicOfCancelledBatch: the output panics with the answers of a batch that the end
// of the context cuts off, which Serve itself writes. The panic goes on when the tool that
// runs has ended, which waits here until the log has the panic.
func TestHostPanicOfCancelledBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	begun, logged, over := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(over)
	var ended atomic.Bool
	opts := Options{Logf: func(format string, args ...any) {
		if strings.HasPrefix(fmt.Sprintf(format, args...), "panic: mine\ngoroutine ") {
			close(logged)
		}
	}}
	opts.Exec.Tools = []orochi.Tool{{Name: "wait", Call: func(ctx context.Context, _ string) (string, error) {
		close(begun)
		<-ctx.Done()
		select {
		case <-logged:
			ended.Store(true)
		case <-over:
		}
		return "", ctx.Err()
	}}}
	call := func(id int, code string) string {
		return requestText(id, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": code}})
	}
	// The ping of the batch has its answer, and its call waits for the one that runs.
	input := blockedInput{strings.NewReader(requestText(1, "initialize", initializeParams("2025-03-26")) + "\n" +
		notificationText("notifications/initialized", nil) + "\n" + call(2, "import tools; tools.wait()") + "\n" +
		"[" + requestText(41, "ping", nil) + "," + call(3, "1") + "]\n" + requestText(4, "ping", nil) + "\n"), make(chan struct{})}
	defer close(input.ends)
	output := &batchPanics{answered: make(chan struct{})}
	go func() {
		<-begun
		<-output.answered // the last ping: the batch is in the queue
		cancel()
	}()
	defer func() {
		if r := recover(); r != "mine" || !ended.Load() {
			t.Errorf("Serve panics with %v; the tool has ended: %v", r, ended.Load())
		}
	}()
	t.Errorf("Serve returned %v", Serve(ctx, input, output, opts))
}

// batchPanics panics with the answers of a batch, and says when the ping 4 has its answer.
type batchPanics struct{ answered chan struct{} }

func (w *batchPanics) Write(p []byte) (int, error) {
	if p[0] == '[' {
		panic("mine")
	}
	if strings.Contains(string(p), `"id":4`) {
		close(w.answered)
	}
	return len(p), nil
}

// steps is an input whose reads are functions, and then at its end.
type steps []func(p []byte) int

func (s *steps) Read(p []byte) (int, error) {
	if len(*s) == 0 {
		return 0, io.EOF
	}
	step := (*s)[0]
	*s = (*s)[1:]
	return step(p), nil
}

// panicsOnce is an output that panics with the answer 2, and counts the writes from then on.
type panicsOnce struct{ writes atomic.Int32 }

func (w *panicsOnce) Write(p []byte) (int, error) {
	if w.writes.Load() != 0 {
		w.writes.Add(1)
	}
	if strings.Contains(string(p), `"id":2`) {
		w.writes.Add(1)
		panic("mine")
	}
	return len(p), nil
}

// TestHostPanicOfOutput: an output that has panicked gets nothing more, as the answer to a
// message that comes later.
func TestHostPanicOfOutput(t *testing.T) {
	logged, answered, output := make(chan struct{}), make(chan struct{}), &panicsOnce{}
	opts := Options{Logf: func(string, ...any) { close(logged) }}
	input := &steps{
		func(p []byte) int {
			// The call panics in the worker, while the input is read.
			return copy(p, requestText(1, "initialize", initializeParams("2025-06-18"))+"\n"+notificationText("notifications/initialized", nil)+"\n"+requestText(2, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": "1"}})+"\n")
		},
		func(p []byte) int { <-logged; return copy(p, requestText(3, "ping", nil)+"\n") },
		func([]byte) int { close(answered); return 0 }, // the ping has been handled
	}
	defer func() {
		if r := recover(); r != "mine" {
			t.Errorf("Serve panics with %v", r)
		}
		<-answered
		if n := output.writes.Load(); n != 1 {
			t.Errorf("%d writes", n)
		}
	}()
	t.Errorf("Serve returned %v", Serve(context.Background(), input, output, opts))
}

// TestHostPanics: the panic of a tool, the input, the output or the Logf of the host's goes
// out of Serve, which has ended its goroutines and the session, also when Logf is slow.
func TestHostPanics(t *testing.T) {
	for _, what := range []string{"tool", "input", "output", "Logf", "Logf after a tool"} {
		t.Run(what, func(t *testing.T) {
			logs := make(chan string, 10)
			opts := Options{Logf: func(format string, args ...any) {
				time.Sleep(20 * time.Millisecond)
				logs <- fmt.Sprintf(format, args...)
			}}
			opts.Exec.Tools = []orochi.Tool{{Name: "boom", Call: func(context.Context, string) (string, error) { PanicOfHost("mine"); return "", nil }}}
			if strings.HasPrefix(what, "Logf") {
				opts.Logf = func(string, ...any) { panic("mine") }
			}
			code := "40 + 1"
			switch what {
			case "tool", "Logf after a tool":
				code = "import tools; tools.boom()"
			case "Logf":
				code = "import _mistake; _mistake.pointer()" // the log has it
			}
			var input io.Reader = strings.NewReader(requestText(1, "initialize", initializeParams("2025-06-18")) + "\n" +
				notificationText("notifications/initialized", nil) + "\n" +
				requestText(2, "tools/call", map[string]any{"name": "run_python", "arguments": map[string]any{"code": code}}) + "\n")
			output := io.Discard
			switch what {
			case "input":
				input = readerPanics{input}
			case "output":
				output = writerPanics{output}
			}
			func() {
				defer func() {
					if r := recover(); r != "mine" {
						t.Errorf("Serve panics with %v", r)
					}
				}()
				err := Serve(context.Background(), input, output, opts)
				t.Errorf("Serve returned %v", err)
			}()
			if strings.HasPrefix(what, "Logf") {
				return
			}
			close(logs)
			got := ""
			for line := range logs {
				got += line + "\n"
			}
			if strings.Count(got, "panic: mine\ngoroutine ") != 1 || !strings.Contains(got, "_test.go") {
				t.Errorf("log: %s", got)
			}
		})
	}
}
