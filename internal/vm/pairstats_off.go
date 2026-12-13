//go:build !pairstats

package vm

import "github.com/i2y/orochi/internal/bytecode"

// pairStatsEnabled is false in ordinary builds; see pairstats_on.go.
const pairStatsEnabled = false

func pairStatsCount(bytecode.Op, uint8) {}

func PairStatsDump() {}
