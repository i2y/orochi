package pydantic

import (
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
