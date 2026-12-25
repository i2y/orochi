package orochi

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
)

// callOrderWriter is the host's end of the child's output: it answers each
// tool call at once, and records the identifiers of the calls in the order of
// their lines.
type callOrderWriter struct {
	c   *childServer
	ids []int64
}

func (w *callOrderWriter) Write(p []byte) (int, error) {
	var m childMsg
	if err := json.Unmarshal(bytes.TrimSuffix(p, []byte("\n")), &m); err != nil {
		return 0, err
	}
	if m.Type == "tool_call" {
		w.ids = append(w.ids, m.Call)
		w.c.mu.Lock()
		ch := w.c.calls[m.Call]
		w.c.mu.Unlock()
		ch <- &childMsg{Type: "tool_result", Call: m.Call, Out: bstr("ok")}
	}
	return len(p), nil
}

// TestChildToolCallOrder checks that the tool calls of the child's threads
// reach the host in the order of their identifiers, as the protocol has it:
// the host takes an identifier that is not greater than the last one for a
// repeated call, and kills the child.
func TestChildToolCallOrder(t *testing.T) {
	const threads, calls = 32, 200
	c := &childServer{lineCap: 1 << 20, calls: map[int64]chan *childMsg{}}
	w := &callOrderWriter{c: c}
	c.out = w
	var wg sync.WaitGroup
	for range threads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range calls {
				if out, err := c.callTool(context.Background(), "t", "{}"); err != nil || out != "ok" {
					t.Errorf("callTool: %q, %v", out, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if len(w.ids) != threads*calls {
		t.Fatalf("%d calls written, want %d", len(w.ids), threads*calls)
	}
	for i := 1; i < len(w.ids); i++ {
		if w.ids[i] <= w.ids[i-1] {
			t.Fatalf("the call %d was written after the call %d", w.ids[i], w.ids[i-1])
		}
	}
}

// TestChildPostOrder checks that the host learns what the code did in the order in
// which it did it: what post queues, as it does not wait for the host, goes before the
// next call of any thread and before the result of the Execute.
func TestChildPostOrder(t *testing.T) {
	var out bytes.Buffer // wmu guards it
	c := &childServer{lineCap: 1 << 20, calls: map[int64]chan *childMsg{}, out: &out}
	var want, got []string
	for range 1000 {
		passed := c.dequeueTool(1, 1)
		if _, _, err := c.beginTool("t", "{}", 0); err != nil {
			t.Fatal(err)
		}
		passed()
		c.write(&childMsg{Type: "result"})
		want = append(want, "tool_dequeue", "tool_call", "loop_passed", "result")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	for line := range bytes.Lines(out.Bytes()) {
		var m childMsg
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Type)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%d messages, want %d; the first are %v, want %v", len(got), len(want), got[:min(len(got), 8)], want[:8])
	}
}
