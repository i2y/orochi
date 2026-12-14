package vm

import (
	"sync"
	"sync/atomic"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/frozen"
)

// currentFrozenCodeFingerprint is the fingerprint of the bytecode format
// this executable runs. OnceValue computes it once per process, not once
// per frozen module.
var currentFrozenCodeFingerprint = sync.OnceValue(func() string {
	return bytecode.FormatFingerprint(uint32(PYC_MAGIC_NUMBER))
})

// embeddedFrozenCodeFingerprint is the fingerprint the generated embedded
// code was marshaled for. It is a variable so tests can exercise the
// mismatch fallback; production code never changes it.
var embeddedFrozenCodeFingerprint = frozen.CodeFingerprint

// frozenSourceCompilations counts fallback compilations of embedded frozen
// sources. Tests use it to see that a fingerprint mismatch really compiled
// rather than unmarshaled.
var frozenSourceCompilations atomic.Int64

func noteFrozenSourceCompilation() {
	frozenSourceCompilations.Add(1)
}

// embeddedMarshaledFrozenCode returns generated marshaled code only when it
// was marshaled for the bytecode format this executable runs. Otherwise the
// caller takes its embedded-source fallback, as for a missing entry.
func embeddedMarshaledFrozenCode(frozenid string) (string, bool) {
	if embeddedFrozenCodeFingerprint != currentFrozenCodeFingerprint() {
		return "", false
	}
	return frozen.MarshaledCode(frozenid)
}
