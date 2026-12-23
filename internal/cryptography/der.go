package cryptography

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

/* ----- DER, as strict as the original's reader */

const (
	tagInteger     = 0x02
	tagBitString   = 0x03
	tagOctetString = 0x04
	tagNull        = 0x05
	tagOID         = 0x06
	tagSequence    = 0x30
)

var (
	errExtraData    = errors.New("extra data")
	errInvalidValue = errors.New("invalid value")
	errLength       = errors.New("invalid length")
)

// der reads elements one after another. The first error stays in err, and
// every read after it returns nothing.
type der struct {
	rest []byte
	err  error
}

func (d *der) fail(err error) {
	if d.err == nil {
		d.err = err
	}
	d.rest = nil
}

func shortData(n int) error { return fmt.Errorf("short data (needed at least %d additional bytes)", n) }

// next reads an element of any tag of one byte.
func (d *der) next() (tag byte, content []byte) {
	if d.err != nil {
		return 0, nil
	}
	b := d.rest
	if len(b) == 0 {
		d.fail(shortData(1))
		return 0, nil
	}
	tag = b[0]
	if tag&0x1f == 0x1f {
		d.fail(errors.New("invalid tag"))
		return 0, nil
	}
	if len(b) == 1 {
		d.fail(shortData(1))
		return 0, nil
	}
	n, head := int(b[1]), 2
	if n >= 0x80 {
		size := n & 0x7f
		if size == 0 || size > 4 {
			d.fail(errLength)
			return 0, nil
		}
		head += size
		if len(b) < head {
			d.fail(shortData(head - len(b)))
			return 0, nil
		}
		n = 0
		for _, c := range b[2:head] {
			n = n<<8 | int(c)
		}
		// The shortest form is the only one.
		if b[2] == 0 || n < 0x80 {
			d.fail(errLength)
			return 0, nil
		}
	}
	if n > len(b)-head {
		d.fail(shortData(n - (len(b) - head)))
		return 0, nil
	}
	d.rest = b[head+n:]
	return tag, b[head : head+n]
}

// peek reports whether an element of the tag follows.
func (d *der) peek(tag byte) bool { return d.err == nil && len(d.rest) > 0 && d.rest[0] == tag }

// element reads an element of the tag.
func (d *der) element(tag byte) []byte {
	got, content := d.next()
	if d.err == nil && got != tag {
		d.fail(fmt.Errorf("unexpected tag (got %#02x)", got))
		return nil
	}
	return content
}

func (d *der) sequence() *der {
	content := d.element(tagSequence)
	return &der{rest: content, err: d.err}
}

// end reports the error of the elements read, or that some are left.
func (d *der) end() error {
	if d.err == nil && len(d.rest) != 0 {
		d.fail(errExtraData)
	}
	return d.err
}

// uint reads an INTEGER that is not negative.
func (d *der) uint() *big.Int {
	b := d.element(tagInteger)
	switch {
	case d.err != nil:
		return new(big.Int)
	case len(b) == 0,
		len(b) > 1 && b[0] == 0 && b[1] < 0x80,
		b[0] >= 0x80:
		d.fail(errInvalidValue)
		return new(big.Int)
	}
	return new(big.Int).SetBytes(b)
}

// small reads an INTEGER from 0 to 1<<31-1.
func (d *der) small() int {
	n := d.uint()
	if d.err == nil && (!n.IsInt64() || n.Int64() > 1<<31-1) {
		d.fail(errInvalidValue)
	}
	if d.err != nil {
		return 0
	}
	return int(n.Int64())
}

// oid reads an OBJECT IDENTIFIER as dotted text.
func (d *der) oid() string {
	b := d.element(tagOID)
	if d.err != nil {
		return ""
	}
	text, ok := oidText(b)
	if !ok {
		d.fail(errInvalidValue)
	}
	return text
}

// null reads a NULL if one follows.
func (d *der) null() {
	if d.peek(tagNull) && len(d.element(tagNull)) != 0 {
		d.fail(errInvalidValue)
	}
}

// maxOID is the most bytes that the encoding of an identifier can have.
const maxOID = 63

func oidText(b []byte) (string, bool) {
	if len(b) == 0 || len(b) > maxOID || b[len(b)-1] >= 0x80 {
		return "", false
	}
	var parts []string
	n := new(big.Int)
	start := true
	for _, c := range b {
		if start && c == 0x80 {
			return "", false
		}
		n.Lsh(n, 7).Or(n, big.NewInt(int64(c&0x7f)))
		if start = c < 0x80; !start {
			continue
		}
		if parts == nil {
			first := int64(2)
			if n.Cmp(big.NewInt(80)) < 0 {
				first = n.Int64() / 40
			}
			parts = append(parts, fmt.Sprint(first))
			n.Sub(n, big.NewInt(first*40))
		}
		parts = append(parts, n.String())
		n.SetInt64(0)
	}
	return strings.Join(parts, "."), true
}

// parseOID checks a dotted identifier and returns it without leading zeros.
func parseOID(text string) (string, bool) {
	if len(text) > maxOID*4 {
		return "", false
	}
	parts := strings.Split(text, ".")
	if len(parts) < 2 {
		return "", false
	}
	for i, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return "", false
		}
		if parts[i] = strings.TrimLeft(p, "0"); parts[i] == "" {
			parts[i] = "0"
		}
	}
	if len(parts[0]) > 1 || parts[0] > "2" || parts[0] < "2" && (len(parts[1]) > 2 || len(parts[1]) == 2 && parts[1] >= "40") {
		return "", false
	}
	dotted := strings.Join(parts, ".")
	return dotted, len(oidBytes(dotted)) <= maxOID
}

// oidBytes returns the content of the encoding of a valid identifier.
func oidBytes(dotted string) []byte {
	parts := strings.Split(dotted, ".")
	var out []byte
	for i, p := range parts[1:] {
		n, _ := new(big.Int).SetString(p, 10)
		if i == 0 {
			n.Add(n, big.NewInt(int64(parts[0][0]-'0')*40))
		}
		start := len(out)
		for first := true; first || n.Sign() != 0; first = false {
			c := byte(n.Uint64() & 0x7f)
			if !first {
				c |= 0x80
			}
			out = append(out, c)
			n.Rsh(n, 7)
		}
		slices.Reverse(out[start:])
	}
	return out
}

// element encodes an element.
func element(tag byte, contents ...[]byte) []byte {
	n := 0
	for _, c := range contents {
		n += len(c)
	}
	out := []byte{tag}
	if n < 0x80 {
		out = append(out, byte(n))
	} else {
		size := big.NewInt(int64(n)).Bytes()
		out = append(append(out, 0x80|byte(len(size))), size...)
	}
	for _, c := range contents {
		out = append(out, c...)
	}
	return out
}

func integer(n *big.Int) []byte {
	b := n.Bytes()
	if len(b) == 0 || b[0] >= 0x80 {
		b = append([]byte{0}, b...)
	}
	return element(tagInteger, b)
}

func smallInteger(n int64) []byte { return integer(big.NewInt(n)) }

func oidElement(dotted string) []byte { return element(tagOID, oidBytes(dotted)) }

var null = []byte{tagNull, 0}
