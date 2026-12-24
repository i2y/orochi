//go:build darwin || linux

package orochi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestChildAsyncVersion checks the versions of the protocol between a host and a
// child of different builds. A host whose tools are not asynchronous speaks
// version 1, which every child knows; one with an asynchronous tool refuses a
// child that knows version 1 alone.
func TestChildAsyncVersion(t *testing.T) {
	call := func(ctx context.Context, args string) (string, error) { return "1", nil }
	plain, async := Tool{Name: "s", Call: call}, Tool{Name: "a", Call: call, Async: true}
	// The host with a child that writes init to a file and is ready with a
	// version, or refuses as a child of version 1 does.
	dir := t.TempDir()
	if strings.Contains(dir, "'") {
		t.Skipf("the path %q needs quoting", dir)
	}
	for _, c := range []struct {
		name, ready string
		tools       []Tool
		version     string // of init
		want        string // the error
	}{
		{"old child, plain tool", `{"type":"ready","version":1}`, []Tool{plain}, `"version":1,`, ""},
		{"old child, asynchronous tool", `{"type":"ready","version":1,"failed":true,"error":"eA=="}`, []Tool{plain, async}, `"version":2,`, "Tool.Async"},
		{"new child, asynchronous tool", `{"type":"ready","version":2}`, []Tool{async}, `"version":2,`, ""},
		{"a later version", `{"type":"ready","version":3}`, []Tool{async}, `"version":2,`, "version 3"},
		{"version 2 for 1", `{"type":"ready","version":2}`, []Tool{plain}, `"version":1,`, "version 2"},
	} {
		file := filepath.Join(dir, "init")
		e, err := NewExecutor(ExecOptions{Backend: ChildProcess, Confine: ConfineNone, Tools: c.tools, CancelGrace: 100 * time.Millisecond,
			Command: []string{"/bin/sh", "-c", `read -r init; printf '%s\n' "$init" > '` + file + `'; echo '` + c.ready + `'; read -r x; echo '{"type":"closed"}'`}})
		if err == nil {
			e.Close()
		}
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want %q", c.name, err, c.want)
		}
		init, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(init), c.version) || strings.Contains(string(init), `"async"`) != (c.version == `"version":2,`) {
			t.Errorf("%s: init %s", c.name, init)
		}
	}
	// The child with a host of version 1, whose messages this package has always
	// sent, and with one of a later version.
	for _, c := range []struct {
		init, want string
		code       int
	}{
		{`{"type":"init","version":1,"init":{"tools":[{"name":"cw==","description":"","params":[]}]}}`, `"version":1`, 0},
		{`{"type":"init","version":2,"init":{"tools":[{"name":"cw==","description":"","params":[],"async":true}]}}`, `"version":2`, 0},
		{`{"type":"init","version":3,"init":{}}`, `"failed":true`, 2},
	} {
		command := childCommand()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		cmd := exec.CommandContext(ctx, command[0], command[1:]...)
		// Without the variable the test binary would run its tests, this one too.
		cmd.Env = []string{childEnvVar + "=1"}
		cmd.Stdin = strings.NewReader(c.init + "\n" + `{"type":"close"}` + "\n")
		out, _ := cmd.Output()
		cancel()
		if code := cmd.ProcessState.ExitCode(); code != c.code || !strings.Contains(string(out), c.want) {
			t.Errorf("%s\nexit %d: %s", c.init, code, out)
		}
	}
}

// TestChildAsyncCancelAlone checks that tool_cancel with Alone ends one call and
// not the waits of the Execute: the next call starts in its slot.
func TestChildAsyncCancelAlone(t *testing.T) {
	var ran atomic.Int32
	tool := Tool{Name: "blk", Async: true, Call: func(ctx context.Context, args string) (string, error) {
		if ran.Add(1) == 1 {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "second", nil
	}}
	opts := fakeChild(`read y
echo '{"type":"tool_call","call":1,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_call","call":2,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_cancel","call":1,"alone":true}'
read r1; read r2
v=$(printf '%s\n%s' "$r1" "$r2" | base64 | tr -d '\n')
printf '{"type":"result","id":1,"result":{"stop":"finished","value":"%s"}}\n' "$v"
read z; echo '{"type":"closed"}'`)
	opts.Command[2] = strings.Replace(opts.Command[2], `"version":1`, `"version":2`, 1)
	opts.Tools = []Tool{tool}
	opts.Limits = Limits{MaxConcurrentToolCalls: 1, Timeout: time.Minute}
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	res := execute(t, e, "1")
	checkStop(t, res, StopFinished, "")
	replies := map[int64]childMsg{}
	for _, line := range strings.Split(res.Value, "\n") {
		var m childMsg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%v: %s", err, res.Value)
		}
		replies[m.Call] = m
	}
	if !replies[1].Failed || replies[2].Failed || string(replies[2].Out) != "second" || ran.Load() != 2 {
		t.Errorf("replies %s, %d calls ran", res.Value, ran.Load())
	}
}

// TestChildAsyncWaitsEnd checks tool_waits_end: the calls of asynchronous tools
// that wait are not run, in the slot of a call that is cancelled after it either,
// and a later call of the Execute runs.
func TestChildAsyncWaitsEnd(t *testing.T) {
	var ran atomic.Int32
	tool := Tool{Name: "blk", Async: true, Call: func(ctx context.Context, args string) (string, error) {
		if ran.Add(1) == 1 {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "later", nil
	}}
	opts := fakeChild(`read y
echo '{"type":"tool_call","call":1,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_call","call":2,"tool":"Ymxr","args":"e30="}'
echo '{"type":"tool_waits_end"}'
read r1
echo '{"type":"tool_cancel","call":1,"alone":true}'
read r2
echo '{"type":"tool_call","call":3,"tool":"Ymxr","args":"e30="}'
read r3
v=$(printf '%s\n%s\n%s' "$r1" "$r2" "$r3" | base64 | tr -d '\n')
printf '{"type":"result","id":1,"result":{"stop":"finished","value":"%s"}}\n' "$v"
read z; echo '{"type":"closed"}'`)
	opts.Command[2] = strings.Replace(opts.Command[2], `"version":1`, `"version":2`, 1)
	opts.Tools = []Tool{tool}
	opts.Limits = Limits{MaxConcurrentToolCalls: 1, Timeout: time.Minute}
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	res := execute(t, e, "1")
	checkStop(t, res, StopFinished, "")
	var replies []childMsg
	for _, line := range strings.Split(res.Value, "\n") {
		var m childMsg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%v: %s", err, res.Value)
		}
		replies = append(replies, m)
	}
	// The time limit would end the wait too: Ended says that it had passed.
	if len(replies) != 3 || replies[0].Call != 2 || string(replies[0].Error) != notRun("blk") || replies[0].Ended || replies[1].Call != 1 || string(replies[2].Out) != "later" || ran.Load() != 2 {
		t.Errorf("replies %s, %d calls ran", res.Value, ran.Load())
	}
}

// TestChildAsyncDequeue checks tool_dequeue and loop_passed: a call that waits is
// not run, the others of its loop wait for loop_passed, and a child that does not
// send it holds up no call of the next Execute. The end of an Execute starts none of
// those that wait: the messages that would cancel them can come after the result.
func TestChildAsyncDequeue(t *testing.T) {
	var ran atomic.Int32
	call := func(ctx context.Context, args string) (string, error) { ran.Add(1); return "ran", nil }
	wait := func(ctx context.Context, args string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	opts := fakeChild(`call() { echo '{"type":"tool_call","call":'$1',"tool":"'$2'","args":"e30=","loop":'$3'}'; }
result() { printf '{"type":"result","id":%s,"result":{"stop":"finished","value":"%s"}}\n' $1 "$(printf '%s' "$2" | base64 | tr -d '\n')"; }
read y
call 1 d2FpdA== 7; call 2 Ymxr 7; call 3 Ymxr 7
echo '{"type":"tool_dequeue","call":2}'
read r2
echo '{"type":"tool_dequeue","call":1}'
echo '{"type":"tool_cancel","call":1,"alone":true}'
read r1
call 4 Ymxr 8
read r4
echo '{"type":"loop_passed","loop":7}'
read r3
result 1 "$r2
$r1
$r4
$r3"
read y
call 5 d2FpdA== 7; call 6 d2FpdA== 7; call 7 Ymxr 7
echo '{"type":"tool_dequeue","call":6}'
read r6
echo '{"type":"tool_dequeue","call":5}'
echo '{"type":"tool_cancel","call":5,"alone":true}'
read r5
result 2 "$r6
$r5"
while read y; do case "$y" in *'"type":"execute"'*) break;; esac; done
call 8 Ymxr 7
while read r8; do case "$r8" in *'"call":8,'*) break;; esac; done
result 3 "$r8"
read z; echo '{"type":"closed"}'`)
	opts.Command[2] = strings.Replace(opts.Command[2], `"version":1`, `"version":2`, 1)
	opts.Tools = []Tool{{Name: "blk", Async: true, Call: call}, {Name: "wait", Async: true, Call: wait}}
	opts.Limits = Limits{MaxConcurrentToolCalls: 1, Timeout: time.Minute}
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for i, want := range []string{"2 not run, 1 failed, 4 ran, 3 ran", "6 not run, 5 failed", "8 ran"} {
		res := execute(t, e, "1")
		checkStop(t, res, StopFinished, "")
		var got []string
		for _, line := range strings.Split(res.Value, "\n") {
			var m childMsg
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("%v: %s", err, res.Value)
			}
			what := string(m.Out)
			if m.Failed {
				what = "failed"
				if string(m.Error) == notRun("blk") || string(m.Error) == notRun("wait") {
					what = "not run"
				}
			}
			got = append(got, fmt.Sprint(m.Call, " ", what))
		}
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("Execute %d: %s, want %s", i+1, s, want)
		}
		gateEmpty(t, e)
		if n := ran.Swap(0); int(n) != strings.Count(want, " ran") {
			t.Errorf("Execute %d: %d calls ran, want those of %s", i+1, n, want)
		}
	}
}
