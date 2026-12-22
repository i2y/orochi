package pydantic

import "testing"

// TestValidators runs the programs for the validators of the files val_*.go.
func TestValidators(t *testing.T) {
	runPrograms(t, "val_bytes", "val_decimal", "val_objects", "val_uuid")
}
