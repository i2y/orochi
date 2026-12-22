package pydantic

import "testing"

// TestSerializers runs the programs for the serializers that are not among
// those of TestOracle.
func TestSerializers(t *testing.T) { runPrograms(t, "ser_*") }
