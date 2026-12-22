package pydantic

import "testing"

func TestErrors(t *testing.T) {
	runPrograms(t, "err_types", "err_validation", "err_exceptions", "err_markers", "err_classes")
}
