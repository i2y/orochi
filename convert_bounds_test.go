package orochi

import (
	"context"
	"errors"
	"testing"
)

// sharedItems is Python code that makes containers with far more items than
// objects: x and d have 2**17 items, wide has a million.
const sharedItems = `
x = []
d = {}
for _ in range(16):
    x = [x, x]
    d = {'a': d, 'b': d}
wide = [(0,) * 1000] * 1000
class Long(list):
    def __len__(self):
        return 2**62
`

// TestConversionEndsWithRun checks that the conversion of Python containers
// to Go values, for the parameters of a host function and by ToGo, ends with
// the budget of the Run, and that the room for the items does not follow the
// __len__ of a subclass of list, which ended the process.
func TestConversionEndsWithRun(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("host", Members{
			"any":     FuncOf("any", func(v any) {}),
			"matrix":  FuncOf("matrix", func(v [][]int64) {}),
			"rest":    FuncOf("rest", func(v ...any) {}),
			"mapping": FuncOf("mapping", func(v map[string]any) {}),
			"togo": Func("togo", func(th *Thread, args Args) (Object, error) {
				var v any
				return None, th.ToGo(args.Arg(0), &v)
			}),
		})}
	})
	defer closeTestInterpreter(t, it)
	for _, src := range []string{
		"host.any(x)", "host.any(d)", "host.matrix(wide)", "host.rest(1, x)", "host.mapping(d)", "host.togo(x)",
	} {
		t.Run(src, func(t *testing.T) {
			err, _ := runWithBudget(t, it, "import host\n"+sharedItems, src, 50_000)
			checkInterrupted(t, err, ErrMaxSteps)
			// Fewer items than the budget are converted.
			if err, _ := runWithBudget(t, it, "", "host.any(x[0][0][0][0])", 50_000); err != nil {
				t.Errorf("the conversion of 2**13 items: %v", err)
			}
		})
	}
	for _, src := range []string{"host.any(Long([1, 2]))", "host.matrix([Long([1, 2])])"} {
		err, _ := runWithBudget(t, it, "import host\n"+sharedItems, src, 50_000)
		var exc *Exception
		if !errors.As(err, &exc) || exc.Type != "IndexError" {
			t.Errorf("%s returned %v, want an IndexError", src, err)
		}
	}
}

// TestConversionAfterCancel checks that a Run's function whose code was
// interrupted can still convert what the code left, when that is short.
func TestConversionAfterCancel(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("found = []"); err != nil {
			return err
		}
		obj, err := th.Eval("found")
		if err != nil {
			return err
		}
		th.SetMaxSteps(1000)
		var exc *Exception
		if err := th.Exec("found += 1, 2, 3\nwhile True: pass"); !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
			t.Fatalf("Exec returned %v, want a KeyboardInterrupt", err)
		}
		for range 2000 {
			var found []int64
			if err := th.ToGo(obj, &found); err != nil || len(found) != 3 {
				t.Fatalf("ToGo after the interrupt: %v, %v", found, err)
			}
		}
		return nil
	})
	if !errors.Is(err, ErrMaxSteps) {
		t.Errorf("Run returned %v, want ErrMaxSteps", err)
	}
}

// TestConversionMemoryLimit checks that the memory limit stops a conversion:
// a list of 23 levels has 2**24 items here, which take over 400 MB in Go.
func TestConversionMemoryLimit(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	setTestMemoryLimit(t, 64<<20)
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("x = []\nfor _ in range(23): x = [x, x]"); err != nil {
			return err
		}
		obj, err := th.Eval("x")
		if err != nil {
			return err
		}
		var v any
		return th.ToGo(obj, &v)
	})
	var exc *Exception
	if !errors.As(err, &exc) || exc.Type != "MemoryError" {
		t.Errorf("ToGo returned %v, want a MemoryError", err)
	}
}
