package mpdec

import (
	"strings"
	"testing"
)

// TestParseShort compares the short way of QsetString with the general one,
// which "e0" at the end of the text leads to.
func TestParseShort(t *testing.T) {
	var texts []string
	for _, number := range []string{
		"0", "00", "1", "9", "10", "007", "1.", ".5", "0.", ".0", "0.0", "0.00", "0.05", "00.50", "1.50", "3.14", "19.99",
		"100.00", "1234567.89", "9999999999999999999", "1234567890.123456789", ".1234567890123456789",
		"1234567890123456789.", "0000000000000000001", "0.0000000000000000001", "12345678901234567890", "10000000000000000000",
	} {
		texts = append(texts, number, "-"+number, "+"+number)
	}
	small := Maxcontext()
	small.Prec, small.Emax, small.Emin = 5, 3, -3
	max := Maxcontext()
	short := 0
	for _, text := range texts {
		for _, ctx := range []*Context{&max, &small} {
			var gotStatus, wantStatus uint32
			got := QsetString(text, ctx, &gotStatus)
			want := QsetString(text+"e0", ctx, &wantStatus)
			if got.Flags != want.Flags || got.Exp != want.Exp || got.Digits != want.Digits || got.Coeff.small != want.Coeff.small || len(got.Coeff.w) != len(want.Coeff.w) || gotStatus != wantStatus {
				t.Errorf("%q, prec %d: %+v with status %#x, want %+v with status %#x", text, ctx.Prec, got, gotStatus, want, wantStatus)
			}
		}
		if _, ok := parseShort(text); ok {
			short++
		}
	}
	if short < len(texts)*4/5 {
		t.Errorf("only %d of %d texts are short", short, len(texts))
	}
	for _, text := range []string{"", "+", "-", ".", "+.", "1.2.3", "--1", "1-", "1e1", "nan", "inf", "1_0", " 1", "1 ", strings.Repeat("1", 20)} {
		if _, ok := parseShort(text); ok {
			t.Errorf("%q is taken as a short number", text)
		}
	}
}
