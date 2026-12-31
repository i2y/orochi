// Package embedprog puts a Python program into a copy of an executable that
// can run it, the orochi command, and finds it when that executable starts.
// orochi.bundle builds one executable of a program that way, without a
// compiler and a linker.
//
// The program is a part of the executable's file: at the end of an ELF file,
// and before the code signature in a Mach-O file. The variable place, which
// Embed changes in the file, says where the part begins. The part begins with
// a magic and an id that place has too, so that a file that was cut off,
// stripped or replaced is found out.
package embedprog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unsafe"
)

// A Program is a Python program in an executable.
type Program struct {
	Entry    string   // the file of the script, or of the module, in Zip
	Module   string   `json:",omitempty"` // the module that runs as __main__ as with -m, or ""
	Args     []string `json:",omitempty"` // the arguments in front of the command line's
	Packages []string `json:",omitempty"` // the directories in Zip that hold packages, as site-packages does
	Sandbox  *Sandbox `json:",omitempty"` // the program runs in the sandbox, unless nil
	Zip      string   `json:"-"`          // the program's files
}

// Sandbox is what a program in the sandbox may do: the values of the options
// --allow-read, --allow-write and so on.
type Sandbox struct {
	Read, Write, Net, Env []string `json:",omitempty"`
	Exec, Log, NoConfine  bool     `json:",omitempty"`
}

const (
	placeSize = 48
	partSize  = 48 // of the head of the part, which the JSON of the Program and its zip follow
	idSize    = 16
	align     = 16 // of the part in the file

	// partMagic is how the part begins. Its number is that of the format, of
	// place and of the part. It must not be placeMagic, of which an executable
	// has one.
	partMagic = "orochi-program-1"
)

// place is where the part of the program is in the file of the executable:
// the magic, by which Embed finds the variable in the file, the id of the
// part, the offset of the part and its size, which is 0 in an executable
// without a program. Nothing else in an executable may have the magic, so it
// is written here as no str. The first byte is a rare one, for the search.
var place = [placeSize]byte{0xf5, 'o', 'r', 'o', 'c', 'h', 'i', '-', 'p', 'l', 'a', 'c', 'e', '-', '1', 0xf5}

// placeMagic returns the magic of place.
func placeMagic() []byte { return place[:16] }

// errNoPlace is the error of Embed for an executable without the variable place.
var errNoPlace = errors.New("it has no place for a program: it is not an orochi command, or one that was compressed or changed")

// HasProgram reports whether there is a program in the executable whose
// content is exe, and an error when it has no place for one.
func HasProgram(exe []byte) (bool, error) {
	at, err := findPlace(exe)
	if err != nil {
		return false, err
	}
	return binary.LittleEndian.Uint64(exe[at+40:]) != 0, nil
}

// findPlace returns the offset of the variable place in an executable.
func findPlace(exe []byte) (int, error) {
	at := bytes.Index(exe, placeMagic())
	if at < 0 || len(exe)-at < placeSize {
		return 0, errNoPlace
	}
	if bytes.Contains(exe[at+1:], placeMagic()) {
		return 0, errors.New("it has two places for a program")
	}
	return at, nil
}

// Embed returns the executable exe with the program p in it. It changes exe,
// and the result may share its memory. The same arguments give the same bytes.
// When ctx ends, Embed stops within some MB and returns the error of ctx.
func Embed(ctx context.Context, exe []byte, p *Program) ([]byte, error) {
	at, err := findPlace(exe)
	if err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint64(exe[at+40:]) != 0 {
		return nil, errors.New("it has a program in it already")
	}
	head, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write(head)
	for piece := range slices.Chunk(unsafe.Slice(unsafe.StringData(p.Zip), len(p.Zip)), pieceSize) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h.Write(piece)
	}
	id := h.Sum(nil)[:idSize]

	part := make([]byte, 0, partSize+len(head))
	part = append(part, partMagic...)
	part = append(part, id...)
	part = binary.LittleEndian.AppendUint64(part, uint64(len(head)))
	part = binary.LittleEndian.AppendUint64(part, uint64(len(p.Zip)))
	part = append(part, head...)
	size := len(part) + len(p.Zip)

	patch := func(exe []byte, offset int) {
		copy(exe[at+16:], id)
		binary.LittleEndian.PutUint64(exe[at+32:], uint64(offset))
		binary.LittleEndian.PutUint64(exe[at+40:], uint64(size))
	}
	switch {
	case bytes.HasPrefix(exe, []byte("\x7fELF")):
		if err := checkELF(exe); err != nil {
			return nil, err
		}
		offset := roundUp(len(exe), align)
		exe = pad(grow(exe, align+size), offset)
		patch(exe, offset)
		return appendZip(ctx, append(exe, part...), p.Zip)
	case len(exe) >= 4 && binary.LittleEndian.Uint32(exe) == machoMagic64:
		m, err := readMachO(exe)
		if err != nil {
			return nil, err
		}
		if at+placeSize > m.end {
			return nil, errNoPlace
		}
		// What follows m.end is the signature.
		offset := roundUp(m.end, align)
		signature := roundUp(offset+size, align)
		sigSize := signatureSize(signature)
		if int64(signature)+int64(sigSize) > 1<<32-1 {
			return nil, errors.New("the executable would be larger than 4 GB, which a signature cannot cover")
		}
		exe = pad(grow(exe[:m.end], align+size+align+sigSize), offset)
		patch(exe, offset)
		if exe, err = appendZip(ctx, append(exe, part...), p.Zip); err != nil {
			return nil, err
		}
		exe = pad(exe, signature)
		m.extend(exe, signature, sigSize, id)
		return m.sign(ctx, exe)
	case len(exe) >= 4 && (binary.BigEndian.Uint32(exe) == 0xcafebabe || binary.BigEndian.Uint32(exe) == 0xcafebabf):
		return nil, errors.New("it is a universal binary, with one executable for each architecture: take one of them (lipo -thin arm64)")
	}
	return nil, errors.New("it is no executable for macOS or Linux")
}

// open returns the program in the part of place, whose first bytes data has:
// it is as long as place says.
func open(place *[placeSize]byte, data []byte) (*Program, error) {
	if len(data) < partSize || string(data[:16]) != partMagic || !bytes.Equal(data[16:16+idSize], place[16:16+idSize]) {
		return nil, errors.New("what is in its place is something else")
	}
	head, zip := binary.LittleEndian.Uint64(data[32:]), binary.LittleEndian.Uint64(data[40:])
	rest := data[partSize:]
	if head > uint64(len(rest)) || zip != uint64(len(rest))-head {
		return nil, errors.New("its sizes are wrong")
	}
	p := new(Program)
	if err := json.Unmarshal(rest[:head], p); err != nil {
		return nil, fmt.Errorf("its description cannot be read: %w", err)
	}
	if zip != 0 {
		p.Zip = unsafe.String(&rest[head], int(zip))
	}
	return p, nil
}

// pieceSize is how much of the program is copied between two looks at the
// context.
const pieceSize = 1 << 20

// appendZip appends zip to exe, which has the room for it.
func appendZip(ctx context.Context, exe []byte, zip string) ([]byte, error) {
	for len(zip) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := min(len(zip), pieceSize)
		exe, zip = append(exe, zip[:n]...), zip[n:]
	}
	return exe, nil
}

// grow returns b with room for n more bytes.
func grow(b []byte, n int) []byte {
	if cap(b)-len(b) >= n {
		return b
	}
	return append(make([]byte, 0, len(b)+n), b...)
}

// pad returns b with zero bytes behind it up to size.
func pad(b []byte, size int) []byte {
	for len(b) < size {
		b = append(b, 0)
	}
	return b
}

func roundUp(n, to int) int { return (n + to - 1) / to * to }
