package bytecode

import "testing"

func TestFormatFingerprint(t *testing.T) {
	a := FormatFingerprint(0x777d)
	if len(a) != 64 {
		t.Fatalf("fingerprint length is %d", len(a))
	}
	if a != FormatFingerprint(0x777d) {
		t.Fatal("fingerprint is not deterministic")
	}
	if a == FormatFingerprint(0x777c) {
		t.Fatal("fingerprint does not include the magic number")
	}
}
