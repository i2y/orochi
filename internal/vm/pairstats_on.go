//go:build pairstats

package vm

import (
	"bufio"
	"fmt"
	"os"

	"github.com/i2y/orochi/internal/bytecode"
)

// pairStatsEnabled builds the eval loops with a count of every pair of
// instructions they dispatch, written at finalization to the file that
// OROCHI_PAIRSTATS names. It is a diagnostic for choosing instructions to
// combine: go build -tags pairstats ./cmd/orochi.
const pairStatsEnabled = true

var (
	pairStatsTable [2048 * 2048]uint32
	pairStatsPrev  uint32
)

func pairStatsCount(op bytecode.Op, flags uint8) {
	k := uint32(op)<<3 | uint32(flags&7)
	pairStatsTable[pairStatsPrev*2048+k]++
	pairStatsPrev = k
}

func pairStatsName(k uint32) string {
	s := bytecode.Op(k >> 3).String()
	if k&1 != 0 {
		s += "+N"
	}
	if k&2 != 0 {
		s += "+B"
	}
	if k&4 != 0 {
		s += "+C"
	}
	return s
}

func PairStatsDump() {
	path := os.Getenv("OROCHI_PAIRSTATS")
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	for i, n := range pairStatsTable {
		if n != 0 {
			fmt.Fprintf(w, "%d\t%s\t%s\n", n, pairStatsName(uint32(i)/2048), pairStatsName(uint32(i)%2048))
		}
	}
}
