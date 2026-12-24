package pydantic_test

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
)

// stopSetup makes data that take a while in one call each.
const stopSetup = `
from pydantic_core import SchemaSerializer, SchemaValidator, ValidationError, from_json, to_json, to_jsonable_python, core_schema as cs
from workload import Workload
w = Workload()
def check():
    for k in range(24):
        w.check(k)
check()
n = 1_000_000
ints = list(range(n))
strs = ['abc'] * n
rows = [{'a': 1, 'b': 'x', 'c': 2.5}] * (n // 3)
long = 'a' * 10_000_000
row = cs.typed_dict_schema({'a': cs.typed_dict_field(cs.int_schema()), 'b': cs.typed_dict_field(cs.str_schema()), 'c': cs.typed_dict_field(cs.float_schema())})
json_ints, json_rows, json_long = to_json(ints), to_json(rows), to_json(long)
json_escapes = b'"' + b'\\u00e9' * 2_000_000 + b'"'
json_space = b' ' * 20_000_000 + b'1'
def regex(pattern, engine='rust-regex', **k):
    return SchemaValidator(cs.str_schema(pattern=pattern, **k), cs.CoreConfig(regex_engine=engine))
def V(s): return SchemaValidator(s)
def S(s): return SchemaSerializer(s)
errors = None
try: V(cs.list_schema(cs.int_schema())).validate_python(['x'] * 100_000)
except ValidationError as e: errors = e
`

var stopCases = []struct{ name, src string }{
	{"list of ints", "V(cs.list_schema(cs.int_schema())).validate_python(ints)"},
	{"any list", "V(cs.list_schema()).validate_python(ints)"},
	{"set", "V(cs.set_schema(cs.int_schema())).validate_python(ints)"},
	{"list of dicts", "V(cs.list_schema(row)).validate_python(rows)"},
	{"errors", "V(cs.list_schema(cs.int_schema())).validate_python(['x'] * n)"},
	{"union", "V(cs.list_schema(cs.union_schema([cs.int_schema(), cs.str_schema()]))).validate_python(strs)"},
	{"json ints", "V(cs.list_schema(cs.int_schema())).validate_json(json_ints)"},
	{"json rows", "V(cs.list_schema(row)).validate_json(json_rows)"},
	{"json skipped", "V(cs.typed_dict_schema({}, extra_behavior='ignore')).validate_json(b'{\"a\": ' + json_rows + b'}')"},
	{"from_json", "from_json(json_rows)"},
	{"from_json long str", "from_json(json_long)"},
	{"from_json escapes", "from_json(json_escapes)"},
	{"from_json white space", "from_json(json_space)"},
	{"to_json", "to_json(rows)"},
	{"to_json ints", "to_json(ints)"},
	{"to_json indent", "to_json(rows, indent=2)"},
	{"to_json long str", "to_json(long)"},
	{"to_jsonable", "to_jsonable_python(rows)"},
	{"serializer", "S(cs.list_schema(row)).to_json(rows)"},
	{"serializer python", "S(cs.list_schema(row)).to_python(rows)"},
	{"serializer warnings", "S(cs.list_schema(cs.int_schema())).to_python(strs)"},
	{"str of errors", "str(errors)"},
	{"errors()", "errors.errors()"},
	{"errors as json", "errors.json()"},
	{"regex", "regex('[a-q][^u-z]{13}x').validate_python(long)"},
	{"regex backwards", "regex('(a|aa)*b$').validate_python(long)"},
	{"python regex", "regex('(a|aa)*b$', 'python-re').validate_python('a' * 32)"},
	{"regex build", "regex('(?:' * 3 + '\\\\w{100}' + '){10}' * 3)"},
	{"strip and upper", "V(cs.str_schema(strip_whitespace=True, to_upper=True)).validate_python(long)"},
	{"int of a long str", "V(cs.int_schema()).validate_python('1' * 4000 + '_1' * 100)"},
	{"base64", "V(cs.bytes_schema()).validate_json(json_long)"},
	{"url", "V(cs.url_schema()).validate_python('http://a/' + long)"},
	{"decimal", "V(cs.decimal_schema()).validate_python('1' * 10_000_000)"},
}

// TestStopLatency ends the context in the middle of one long call: the Run
// ends soon, and the objects work afterwards.
func TestStopLatency(t *testing.T) {
	it, out := open(t)
	defer it.Close()
	exec(t, it, out, stopSetup)
	for _, c := range stopCases {
		t.Run(c.name, func(t *testing.T) {
			out.Reset()
			start := time.Now()
			err := it.Exec(context.Background(), "try: "+c.src+"\nexcept Exception: pass")
			full := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), full/3)
			defer cancel()
			start = time.Now()
			err = it.Exec(ctx, "try: r = "+c.src+"\nexcept Exception: pass")
			late := time.Since(start) - full/3
			t.Logf("full %v, ended %v after the context: %v", full.Round(time.Millisecond), late.Round(100*time.Microsecond), err)
			if err != nil && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Exec returned %v", err)
			}
			if late > time.Minute {
				t.Errorf("ended %v after the context", late)
			}
			exec(t, it, out, "r = None; check()")
		})
	}
}

// TestStopMemory makes the same calls with a memory limit little above what is
// in use: each ends with a result or a MemoryError, and the objects work
// afterwards.
func TestStopMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector has memory of its own")
	}
	it, out := open(t)
	defer it.Close()
	exec(t, it, out, stopSetup)
	// Its values take some 450 MB, so that a call that raises the MemoryError late
	// stands out from one that made much while a collection ran.
	exec(t, it, out, "json_many = b'[' + b','.join([json_rows] * 4) + b']'")
	for _, c := range append([]struct{ name, src string }{{"from_json many", "from_json(json_many)"}}, stopCases...) {
		t.Run(c.name, func(t *testing.T) {
			out.Reset()
			runtime.GC()
			limit := vm.PyMem_GetMemoryInUse() + 30<<20
			old := orochi.SetMemoryLimit(limit)
			stop, peak := make(chan bool), make(chan uint64)
			go func() {
				var max uint64
				for {
					select {
					case <-stop:
						peak <- max
						return
					case <-time.After(200 * time.Microsecond):
						if v := uint64(vm.PyMem_GetMemoryInUse()); v > max {
							max = v
						}
					}
				}
			}()
			start := time.Now()
			err := it.Exec(context.Background(), "r = 'result'\ntry: "+c.src+"\nexcept MemoryError: r = 'MemoryError'\nexcept Exception as e: r = type(e).__name__ + ' ' + str(e)[:60]\nprint(r, flush=True)")
			took := time.Since(start)
			stop <- true
			over := (int64(<-peak) - int64(limit)) >> 20
			orochi.SetMemoryLimit(old)
			t.Logf("%v, at most %d MB over the limit, %v %.90s", took.Round(time.Millisecond), over, err, out)
			// The memory passes the limit by what the call makes while a collection runs:
			// by up to half of the limit with one processor, which is some 95 MB here.
			if over > 200 {
				t.Errorf("%d MB over the limit", over)
			}
			exec(t, it, out, "e = r = None; check()")
		})
	}
}

// TestStopClose closes interpreters while daemon threads are in the middle of
// validations and serializations.
func TestStopClose(t *testing.T) {
	for name, src := range map[string]string{
		"without Python code": "V(cs.list_schema(cs.int_schema())).validate_python(ints)",
		"json":                "S(cs.list_schema(cs.int_schema())).to_json(V(cs.list_schema(cs.int_schema())).validate_json(json_ints))",
		"functions":           "V(cs.list_schema(cs.no_info_after_validator_function(lambda x: time.sleep(0) or x, cs.int_schema()))).validate_python(ints)",
		"workload":            "check()",
		"regex":               "regex('(a|aa)*b$').isinstance_python(long)",
	} {
		t.Run(name, func(t *testing.T) {
			it, out := open(t)
			exec(t, it, out, stopSetup+`
import threading, time
def run(started):
    while True:
        started.set()
        `+src+`
for _ in range(4):
    e = threading.Event()
    threading.Thread(target=run, args=(e,), daemon=True).start()
    e.wait()
time.sleep(0.05)
`)
			start := time.Now()
			if err := it.Close(); err != nil {
				t.Error(err)
			}
			t.Logf("Close took %v", time.Since(start).Round(time.Millisecond))
		})
	}
	// No thread is left, which would keep all of its interpreter.
	stacks := make([]byte, 1<<20)
	for end := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		all := stacks[:runtime.Stack(stacks, true)]
		if !bytes.Contains(all, []byte("orochi/internal/vm.")) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("a goroutine runs after Close:\n%s", all)
		}
	}
}
