package pydantic

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

func TestErrors(t *testing.T) {
	runPrograms(t, "err_types", "err_validation", "err_exceptions", "err_markers", "err_classes", "err_changes",
		"err_convert", "oracle_err_types")
}

func init() {
	vm.PyImport_AppendInittab("_pydantic_err_testing", func(ts *TS) Value {
		return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
			MName: "_pydantic_err_testing",
			MMethods: []vm.PyMethodDef{{
				MlName: "validate_list", MlMeth: vm.MethFastcallKw(testValidateList), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
			}},
		})
	})
}

var testValidateListArgs = signature{
	function:   "validate_list",
	positional: []string{"function", "values", "title", "hide_input", "cause"},
	required:   3,
}

// testValidateList is the validator of a list whose items a Python function
// validates, for err_convert.py: what the errors go through on their way from
// the function to the exception.
func testValidateList(ts *TS, _ Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [5]Value
	if !testValidateListArgs.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	hideInput, _ := argBool(ts, a[3], "hide_input", false)
	cause, _ := argBool(ts, a[4], "cause", false)
	list := vm.PyList_New(0)
	var lines []lineError
	for i, v := range vm.ObjectOf[vm.ListObject](a[1]).ObItem {
		r := vm.PyObject_CallOneArg(ts, a[0], v)
		if !r.IsNULL() {
			vm.PyList_Append(ts, vm.ValueOf(list), r)
			continue
		}
		e := convertErr(ts, inputValue{py: v})
		switch e.kind {
		case omitErr:
		case lineErrors:
			lines = append(lines, e.withOuterLocation(locInt(int64(i))).lines...)
		default:
			return raiseValError(ts, a[2], inputPython, e, nil, hideInput, cause)
		}
	}
	if len(lines) != 0 {
		return raiseValError(ts, a[2], inputPython, newValErrorLines(lines), nil, hideInput, cause)
	}
	return vm.ValueOf(list)
}

// TestErrorLinks checks the variables that turn the links in str() of an error
// off (include_url_env), and that errors() does not look at them.
func TestErrorLinks(t *testing.T) {
	site, err := filepath.Abs("testdata/site")
	if err != nil {
		t.Fatal(err)
	}
	const links = "True\n"
	const noLinks = "False\n"
	const warned = "PYDANTIC_ERRORS_OMIT_URL is deprecated, use PYDANTIC_ERRORS_INCLUDE_URL instead\n"
	for _, c := range []struct {
		environ []string
		want    string
	}{
		{[]string{}, links},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URL=1"}, links},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URL=TRUE"}, links},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URL="}, noLinks},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URL=yes"}, noLinks},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URLS=0", "PYDANTIC_ERRORS_INCLUDE_UR=0"}, links},
		{[]string{"PYDANTIC_ERRORS_OMIT_URL="}, warned + links},
		{[]string{"PYDANTIC_ERRORS_INCLUDE_URL=1", "PYDANTIC_ERRORS_OMIT_URL=0"}, warned + noLinks},
	} {
		got, err := runPythonEnv(`import sys, warnings
sys.path.insert(0, `+strconv.Quote(site)+`)
from pydantic_core import ValidationError
warnings.simplefilter('always')
warnings.showwarning = lambda message, *args: print(message)
e = ValidationError.from_exception_data('T', [{'type': 'missing'}])
s = str(e)
assert str(e) == s and 'url' in e.errors()[0]
print('/v/missing' in s)
`, c.environ)
		if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v, want %q", c.environ, got, err, c.want)
		}
	}
}
