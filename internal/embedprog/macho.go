package embedprog

// The part of a program in a Mach-O file, and the file's code signature.
//
// A Mach-O file ends with the segment __LINKEDIT, and a signature is the last
// thing in it. The part goes between what the linker wrote there and a new
// signature, so the signature covers it, and codesign finds a file as it
// knows them and can sign it again.
//
// The signature is the one that Go's linker writes, an ad-hoc signature that
// has hashes of the file's pages and no certificate. The layout follows
// cmd/internal/codesign of Go, Copyright 2020 The Go Authors, under the BSD
// license of Go (THIRD_PARTY_NOTICES.md).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"runtime"

	"github.com/i2y/orochi/internal/workers"
)

const (
	machoMagic64  = 0xfeedfacf
	machoHeader   = 32
	machoExecute  = 2 // MH_EXECUTE
	machoSegment  = 0x19
	machoUUID     = 0x1b
	machoCodeSign = 0x1d

	segmentSize      = 72 // of the command, which its sections follow
	sectionSize      = 80
	codeSignSize     = 16
	linkeditPageSize = 16 << 10 // of the kernels for arm64; those for amd64 have 4 KB
)

// machO is what readMachO found in a Mach-O file: offsets in the file.
type machO struct {
	end                int // of the file without its signature
	codeSign           int // the command LC_CODE_SIGNATURE; the end of the commands when there is none
	hasCodeSign        bool
	linkedit           int // the command of the segment __LINKEDIT
	linkeditOff        int // the segment's place in the file
	uuid               int // the 16 bytes of LC_UUID, or 0
	textOff, textFSize uint64
}

// readMachO reads the load commands of a Mach-O file.
func readMachO(exe []byte) (*machO, error) {
	le := binary.LittleEndian
	bad := errors.New("its Mach-O header is damaged")
	if len(exe) < machoHeader {
		return nil, bad
	}
	if le.Uint32(exe[12:]) != machoExecute {
		return nil, errors.New("it is a Mach-O file, but no executable")
	}
	n, size := int(le.Uint32(exe[16:])), int(le.Uint32(exe[20:]))
	if size > len(exe)-machoHeader {
		return nil, bad
	}
	m := new(machO)
	commands := exe[:machoHeader+size]
	contents := len(exe) // where the first section begins
	lastOff := 0
	sigEnd := 0
	at := machoHeader
	for range n {
		if len(commands)-at < 8 {
			return nil, bad
		}
		cmd, cmdSize := le.Uint32(commands[at:]), int(le.Uint32(commands[at+4:]))
		if cmdSize < 8 || cmdSize > len(commands)-at {
			return nil, bad
		}
		c := commands[at : at+cmdSize]
		switch cmd {
		case machoSegment:
			if cmdSize < segmentSize {
				return nil, bad
			}
			off, fsize := le.Uint64(c[40:]), le.Uint64(c[48:])
			if off > uint64(len(exe)) || fsize > uint64(len(exe))-off {
				return nil, errors.New("it is not complete: a segment is behind the end of the file")
			}
			sections := int(le.Uint32(c[64:]))
			if sections > (cmdSize-segmentSize)/sectionSize {
				return nil, bad
			}
			for i := range sections {
				s := c[segmentSize+i*sectionSize:]
				if off := int(le.Uint32(s[48:])); off != 0 {
					contents = min(contents, off)
				}
			}
			switch string(bytes.TrimRight(c[8:24], "\x00")) {
			case "__TEXT":
				m.textOff, m.textFSize = off, fsize
			case "__LINKEDIT":
				m.linkedit, m.linkeditOff = at, int(off)
				m.end = int(off + fsize)
			}
			lastOff = max(lastOff, int(off))
		case machoCodeSign:
			if cmdSize < codeSignSize || m.hasCodeSign {
				return nil, bad
			}
			m.codeSign, m.hasCodeSign = at, true
			sigEnd = int(le.Uint32(c[8:])) + int(le.Uint32(c[12:]))
		case machoUUID:
			if cmdSize < 24 {
				return nil, bad
			}
			m.uuid = at + 8
		}
		at += cmdSize
	}
	if m.linkedit == 0 || lastOff != m.linkeditOff || m.end != len(exe) {
		return nil, errors.New("its last part is not the segment __LINKEDIT")
	}
	if m.hasCodeSign {
		m.end = int(le.Uint32(exe[m.codeSign+8:]))
		if sigEnd != len(exe) || m.end < m.linkeditOff {
			return nil, errors.New("its last part is not the code signature")
		}
		return m, nil
	}
	// Go's linker writes no signature for amd64. The kernels for it need none,
	// but the file gets one, as codesign knows no file with bytes that no
	// command names.
	m.codeSign = at
	if at != len(commands) || contents-at < codeSignSize || !zero(exe[at:at+codeSignSize]) {
		return nil, errors.New("it has no room for a code signature: sign it first (codesign -s -)")
	}
	return m, nil
}

func zero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// extend changes the commands of exe for a signature of sigSize bytes at
// signature, which is the end of exe. id is that of the program.
func (m *machO) extend(exe []byte, signature, sigSize int, id []byte) {
	le := binary.LittleEndian
	if !m.hasCodeSign {
		le.PutUint32(exe[16:], le.Uint32(exe[16:])+1)
		le.PutUint32(exe[20:], le.Uint32(exe[20:])+codeSignSize)
		le.PutUint32(exe[m.codeSign:], machoCodeSign)
		le.PutUint32(exe[m.codeSign+4:], codeSignSize)
	}
	le.PutUint32(exe[m.codeSign+8:], uint32(signature))
	le.PutUint32(exe[m.codeSign+12:], uint32(sigSize))
	fsize := signature + sigSize - m.linkeditOff
	le.PutUint64(exe[m.linkedit+32:], uint64(roundUp(fsize, linkeditPageSize))) // vmsize
	le.PutUint64(exe[m.linkedit+48:], uint64(fsize))
	if m.uuid != 0 {
		// macOS knows programs by their UUID, for example those that may use
		// the local network. Each program has one of its own, a UUID of
		// version 8 (RFC 9562).
		u := exe[m.uuid : m.uuid+16]
		copy(u, id)
		u[6], u[8] = u[6]&0x0f|0x80, u[8]&0x3f|0x80
	}
}

const (
	signPageSize  = 4096
	signID        = "a.out" // the identifier, as Go's linker writes it
	superBlobSize = 12 + 8  // the head and one index entry
	directorySize = 88      // of the CodeDirectory without the identifier and the hashes
	hashesOffset  = directorySize + len(signID) + 1
)

// signatureSize returns the size of the signature of a file of size bytes.
func signatureSize(size int) int {
	return superBlobSize + hashesOffset + (size+signPageSize-1)/signPageSize*sha256.Size
}

// sign returns exe with its signature behind it.
func (m *machO) sign(ctx context.Context, exe []byte) ([]byte, error) {
	be := binary.BigEndian
	size := len(exe)
	pages := (size + signPageSize - 1) / signPageSize
	total := signatureSize(size)

	b := grow(exe, total)
	b = be.AppendUint32(b, 0xfade0cc0) // CSMAGIC_EMBEDDED_SIGNATURE
	b = be.AppendUint32(b, uint32(total))
	b = be.AppendUint32(b, 1)             // one blob
	b = be.AppendUint32(b, 0)             // CSSLOT_CODEDIRECTORY
	b = be.AppendUint32(b, superBlobSize) // its offset

	b = be.AppendUint32(b, 0xfade0c02) // CSMAGIC_CODEDIRECTORY
	b = be.AppendUint32(b, uint32(total-superBlobSize))
	b = be.AppendUint32(b, 0x20400) // the version, which has the fields up to execSegFlags
	b = be.AppendUint32(b, 0x20002) // CS_ADHOC | CS_LINKER_SIGNED
	b = be.AppendUint32(b, uint32(hashesOffset))
	b = be.AppendUint32(b, directorySize) // the offset of the identifier
	b = be.AppendUint32(b, 0)             // no special slots
	b = be.AppendUint32(b, uint32(pages))
	b = be.AppendUint32(b, uint32(size))
	b = append(b, sha256.Size, 2, 0, 12) // CS_HASHTYPE_SHA256, no platform, log2 of the page size
	b = be.AppendUint32(b, 0)
	b = be.AppendUint32(b, 0)           // scatterOffset
	b = be.AppendUint32(b, 0)           // teamOffset
	b = be.AppendUint32(b, 0)           // spare3
	b = be.AppendUint64(b, 0)           // codeLimit64: size has 32 bits
	b = be.AppendUint64(b, m.textOff)   // execSegBase
	b = be.AppendUint64(b, m.textFSize) // execSegLimit
	b = be.AppendUint64(b, 1)           // CS_EXECSEG_MAIN_BINARY
	b = append(append(b, signID...), 0)

	hashes := b[len(b) : len(b)+pages*sha256.Size]
	b = b[:len(b)+len(hashes)]
	const chunk = 1024 // pages
	var wg workers.Group
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for first := 0; first < pages; first += chunk {
		if ctx.Err() != nil {
			break
		}
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }() // also after a panic: the loop waits for it
			for i := first; i < min(first+chunk, pages); i++ {
				sum := sha256.Sum256(b[i*signPageSize : min((i+1)*signPageSize, size)])
				copy(hashes[i*sha256.Size:], sum[:])
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b, nil
}
