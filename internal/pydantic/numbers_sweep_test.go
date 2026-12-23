package pydantic

import "testing"

// TestNumbersSweep takes some ten thousand numbers through the conversions
// between floats, integers, dates and durations. On an arm64 processor Go may
// do a multiplication and an addition as one operation, which rounds once, and
// what a float gives that does not fit an integer type is another number for
// each processor: neither may be seen.
func TestNumbersSweep(t *testing.T) { runPrograms(t, "numbers_sweep") }
