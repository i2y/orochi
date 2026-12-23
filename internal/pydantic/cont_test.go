package pydantic

import (
	"path/filepath"
	"strconv"
	"testing"
)

// TestContainers compares the validators of containers with the original.
func TestContainers(t *testing.T) { runPrograms(t, "cont_*") }

// TestContainerChanges is about containers that change while they are read,
// where the original gives a PanicException and orochi the exception itself.
func TestContainerChanges(t *testing.T) {
	site, err := filepath.Abs("testdata/site")
	if err != nil {
		t.Fatal(err)
	}
	got, err := runPython("import sys; sys.path.insert(0, " + strconv.Quote(site) + ")\n" + `from pydantic_core import SchemaValidator, core_schema as cs
def once(f):
    done = []
    def g(x):
        if not done:
            done.append(1); f()
        return x
    return cs.no_info_plain_validator_function(g)
def run(name, f, x):
    try: print(name, f(x))
    except BaseException as e: print(name, type(e).__name__, e)
x = {1: 2, 3: 4}
run('dict grows', SchemaValidator(cs.dict_schema(once(lambda: x.__setitem__(5, 6)))).validate_python, x)
y = {1: 2, 3: 4}
def swap(): del y[3]; y[7] = 8
run('dict keys', SchemaValidator(cs.dict_schema(once(swap))).validate_python, y)
w = {1: 2}
run('last item adds', SchemaValidator(cs.dict_schema(once(lambda: w.__setitem__(5, 6)))).validate_python, w)
z = {1, 2, 3}
run('set grows', SchemaValidator(cs.list_schema(once(lambda: z.add(9)))).validate_python, z)
class S(set):
    def __iter__(self): raise ValueError('no')
run('set iter', SchemaValidator(cs.set_schema(cs.bool_schema())).validate_python, S([1]))
class N(set):
    def __iter__(self):
        yield 1
        raise ValueError('later')
run('set next', SchemaValidator(cs.set_schema(cs.bool_schema())).validate_python, N([1]))
`)
	if err != nil {
		t.Error(err)
	}
	compareLines(t, `dict grows RuntimeError dictionary changed size during iteration
dict keys RuntimeError dictionary keys changed during iteration
last item adds RuntimeError dictionary changed size during iteration
set grows RuntimeError Set changed size during iteration
set iter ValueError no
set next ValueError later
`, got)
}
