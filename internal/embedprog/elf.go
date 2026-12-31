package embedprog

import (
	"encoding/binary"
	"errors"
)

// checkELF returns an error when an ELF file is none of a program for a
// 64-bit system. Nothing in the file says how long it is, and the kernel maps
// only what the program header names, so what is behind its end is no part of
// the process.
func checkELF(exe []byte) error {
	const etExec, etDyn = 2, 3
	if len(exe) < 64 || exe[4] != 2 || exe[5] != 1 {
		return errors.New("it is no executable for a 64-bit little-endian system")
	}
	if t := binary.LittleEndian.Uint16(exe[16:]); t != etExec && t != etDyn {
		return errors.New("it is an ELF file, but no executable")
	}
	return nil
}
