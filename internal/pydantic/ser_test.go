package pydantic

import "testing"

func TestSerializers(t *testing.T) {
	runPrograms(t, "oracle_ser_containers", "oracle_ser_filters", "oracle_ser_scalars", "oracle_ser_times")
}
