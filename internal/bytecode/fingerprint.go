package bytecode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// FormatFingerprint returns a fingerprint of the bytecode format whose code
// objects a marshaled blob holds: the magic number of the marshal consumer,
// the number, number and name of every operation in order, and the operand
// roles of OperandKinds that Validate and the register-effect rules use. It
// is stable across processes.
func FormatFingerprint(magicNumber uint32) string {
	h := sha256.New()
	fmt.Fprintf(h, "magic=%08x\noperations=%d\n", magicNumber, int(opCount))
	for op := Op(0); op < opCount; op++ {
		kinds := OperandKinds[op]
		fmt.Fprintf(h, "%d:%s:%d:%d:%d\n", int(op), op.String(), kinds[0], kinds[1], kinds[2])
	}
	return hex.EncodeToString(h.Sum(nil))
}
