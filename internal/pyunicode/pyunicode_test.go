package pyunicode

import (
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestIdentifierAndPrintable compares IsXIDStart, IsXIDContinue and
// IsPrintable with CPython for every code point.
func TestIdentifierAndPrintable(t *testing.T) {
	const script = `
import sys
out = bytearray(0x110000)
for cp in range(0x110000):
    c = chr(cp)
    out[cp] = (c != '_' and c.isidentifier()) | (('a' + c).isidentifier() << 1) | (c.isprintable() << 2)
sys.stdout.buffer.write(out)
`
	out, err := cpytest.Command315(t, "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0x110000 {
		t.Fatalf("got %d bytes from CPython", len(out))
	}
	bad := 0
	for cp := rune(0); cp < 0x110000; cp++ {
		want := out[cp]
		got := byte(0)
		if IsXIDStart(cp) {
			got |= 1
		}
		if IsXIDContinue(cp) {
			got |= 2
		}
		if IsPrintable(cp) {
			got |= 4
		}
		if got != want {
			if bad++; bad <= 20 {
				t.Errorf("U+%04X: got %03b, want %03b (bits: XID_Start, XID_Continue, printable)", cp, got, want)
			}
		}
	}
}
