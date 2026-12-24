package mpdec

import "testing"

func testctx() Context {
	ctx := Defaultcontext()
	ctx.Traps = 0
	ctx.Status = 0
	return ctx
}

func dec(coeff uint64, exp int64) Mpd {
	return Mpd{Digits: smallDigits(coeff), Exp: exp, Coeff: coeffSmall(coeff)}
}

func requireSci(t *testing.T, x Mpd, want string) {
	t.Helper()
	if got := ToSci(&x, true, nil); got != want {
		t.Fatalf("ToSci = %q, want %q", got, want)
	}
}

func TestToSci(t *testing.T) {
	requireSci(t, dec(12345, -2), "123.45")
	requireSci(t, dec(12345, 2), "1.2345E+6")
	requireSci(t, dec(1, -7), "1E-7")
	requireSci(t, dec(1, -6), "0.000001")
	requireSci(t, dec(0, -7), "0E-7")
	requireSci(t, Setspecial(MPD_NEG, MPD_INF), "-Infinity")
	n := Setspecial(MPD_POS, MPD_SNAN)
	n.Digits = 2
	n.Coeff = coeffSmall(42)
	requireSci(t, n, "sNaN42")
}

func TestAddSub(t *testing.T) {
	ctx := testctx()
	var st uint32
	a := dec(12345, -2)
	b := dec(5, 0)
	if r := Qadd(&a, &b, &ctx, &st); ToSci(&r, true, nil) != "128.45" {
		t.Fatalf("123.45+5 = %q", ToSci(&r, true, nil))
	}
	if r := Qsub(&a, &b, &ctx, &st); ToSci(&r, true, nil) != "118.45" {
		t.Fatalf("123.45-5 = %q", ToSci(&r, true, nil))
	}
	neg := b
	neg.Flags = MPD_NEG
	if r := Qadd(&a, &neg, &ctx, &st); ToSci(&r, true, nil) != "118.45" {
		t.Fatalf("123.45+(-5) = %q", ToSci(&r, true, nil))
	}
	if r := Qsub(&neg, &a, &ctx, &st); ToSci(&r, true, nil) != "-128.45" {
		t.Fatalf("-5-123.45 = %q", ToSci(&r, true, nil))
	}
}

func TestAddExactZeroSign(t *testing.T) {
	ctx := testctx()
	var st uint32
	a := dec(1, 0)
	b := dec(1, 0)
	b.Flags = MPD_NEG
	r := Qadd(&a, &b, &ctx, &st)
	if ToSci(&r, true, nil) != "0" {
		t.Fatalf("1 + -1 = %q", ToSci(&r, true, nil))
	}
	ctx.Round = MPD_ROUND_FLOOR
	r = Qadd(&a, &b, &ctx, &st)
	if ToSci(&r, true, nil) != "-0" {
		t.Fatalf("floor 1 + -1 = %q", ToSci(&r, true, nil))
	}
}

func TestTinyOperandAddition(t *testing.T) {
	ctx := testctx()
	var st uint32
	a := dec(1, 0)
	b := dec(5, -100)
	r := Qadd(&a, &b, &ctx, &st)
	if ToSci(&r, true, nil) != "1.000000000000000000000000000" {
		t.Fatalf("tiny addition = %q", ToSci(&r, true, nil))
	}
	if st&(MPD_Rounded|MPD_Inexact) != MPD_Rounded|MPD_Inexact {
		t.Fatalf("tiny addition status %#x", st)
	}
}

func TestMul(t *testing.T) {
	ctx := testctx()
	var st uint32
	a := dec(12345, -2)
	b := dec(101, -2)
	r := Qmul(&a, &b, &ctx, &st)
	requireSci(t, r, "124.6845")
	neg := b
	neg.Flags = MPD_NEG
	r = Qmul(&a, &neg, &ctx, &st)
	requireSci(t, r, "-124.6845")
}

func TestHalfEvenRounding(t *testing.T) {
	ctx := testctx()
	ctx.Prec = 1
	var st uint32
	for _, tc := range []struct {
		coeff uint64
		want  string
	}{
		{15, "2E+1"},
		{25, "2E+1"},
		{35, "4E+1"},
		{14, "1E+1"},
		{16, "2E+1"},
	} {
		x := dec(tc.coeff, 0)
		r := Qplus(&x, &ctx, &st)
		if ToSci(&r, true, nil) != tc.want {
			t.Fatalf("round %d = %q, want %q", tc.coeff, ToSci(&r, true, nil), tc.want)
		}
	}
}

func parseForTest(t *testing.T, s string) Mpd {
	t.Helper()
	ctx := testctx()
	var st uint32
	x := QsetString(s, &ctx, &st)
	if st != 0 {
		t.Fatalf("parse %q status %#x", s, st)
	}
	return x
}

func TestParseStrings(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"123.45", "123.45"},
		{"000123.4500", "123.4500"},
		{".001", "0.001"},
		{"1E+3", "1E+3"},
		{"1.2300e-7", "1.2300E-7"},
		{"0.0", "0.0"},
		{"000", "0"},
		{"-0", "-0"},
		{"Infinity", "Infinity"},
		{"-inf", "-Infinity"},
		{"NaN42", "NaN42"},
		{"-sNaN0042", "-sNaN42"},
	} {
		x := parseForTest(t, tc.in)
		if got := ToSci(&x, true, nil); got != tc.want {
			t.Fatalf("parse %q -> %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDiv(t *testing.T) {
	ctx := testctx()
	var st uint32
	for _, tc := range []struct{ a, b, want string }{
		{"1", "2", "0.5"},
		{"1", "3", "0.3333333333333333333333333333"},
		{"123.45", "1.01", "122.2277227722772277227722772"},
		{"10", "4", "2.5"},
		{"1E+3", "8", "125"},
		{"-1", "2", "-0.5"},
	} {
		a := parseForTest(t, tc.a)
		b := parseForTest(t, tc.b)
		st = 0
		r := Qdiv(&a, &b, &ctx, &st)
		if got := ToSci(&r, true, nil); got != tc.want {
			t.Fatalf("%s/%s = %q, want %q (status %#x)", tc.a, tc.b, got, tc.want, st)
		}
	}
}

func TestDivmod(t *testing.T) {
	ctx := testctx()
	var st uint32
	a := parseForTest(t, "123.45")
	b := parseForTest(t, "1.01")
	q, r := Qdivmod(&a, &b, &ctx, &st)
	if got := ToSci(&q, true, nil); got != "122" {
		t.Fatalf("divmod quotient %q", got)
	}
	if got := ToSci(&r, true, nil); got != "0.23" {
		t.Fatalf("divmod remainder %q", got)
	}
}

func TestQuantize(t *testing.T) {
	ctx := testctx()
	var st uint32
	for _, tc := range []struct{ a, quantum, want string }{
		{"2.17", "0.001", "2.170"},
		{"2.149", "0.01", "2.15"},
		{"2.151", "0.01", "2.15"},
		{"2.155", "0.01", "2.16"},
		{"2.145", "0.01", "2.14"},
		{"0", "0.01", "0.00"},
	} {
		a := parseForTest(t, tc.a)
		q := parseForTest(t, tc.quantum)
		st = 0
		r := Qquantize(&a, &q, &ctx, &st)
		if got := ToSci(&r, true, nil); got != tc.want {
			t.Fatalf("quantize(%s,%s) = %q, want %q", tc.a, tc.quantum, got, tc.want)
		}
	}
}

func TestIntegralRounding(t *testing.T) {
	ctx := testctx()
	var st uint32
	for _, tc := range []struct{ in, trunc, floor, ceil string }{
		{"2.5", "2", "2", "3"},
		{"-2.5", "-2", "-3", "-2"},
		{"0.000", "0", "0", "0"},
	} {
		x := parseForTest(t, tc.in)
		if got := ToSci(ptr(Qtrunc(&x, &ctx, &st)), true, nil); got != tc.trunc {
			t.Fatalf("trunc(%s)=%s", tc.in, got)
		}
		if got := ToSci(ptr(Qfloor(&x, &ctx, &st)), true, nil); got != tc.floor {
			t.Fatalf("floor(%s)=%s", tc.in, got)
		}
		if got := ToSci(ptr(Qceil(&x, &ctx, &st)), true, nil); got != tc.ceil {
			t.Fatalf("ceil(%s)=%s", tc.in, got)
		}
	}
}

func ptr(x Mpd) *Mpd { return &x }

func TestSqrt(t *testing.T) {
	cases := []struct {
		in   string
		prec int64
		want string
	}{
		{"2", 10, "1.414213562"},
		{"2", 28, "1.414213562373095048801688724"},
		{"4", 10, "2"},
		{"0", 10, "0"},
		{"1E+8", 10, "1E+4"},
		{"40e9", 5, "2.0E+5"},
		{"0.25", 10, "0.5"},
	}
	for _, c := range cases {
		ctx := Defaultcontext()
		ctx.Prec = c.prec
		st := uint32(0)
		a := QsetStringExact(c.in, &st)
		r := Qsqrt(&a, &ctx, &st)
		got := ToSci(&r, true, nil)
		if got != c.want {
			t.Errorf("sqrt(%s) prec=%d: got %s want %s (status %#x)", c.in, c.prec, got, c.want, st)
		}
	}
}

func TestExp(t *testing.T) {
	cases := []struct {
		in   string
		prec int64
		want string
	}{
		{"0", 28, "1"},
		{"1", 28, "2.718281828459045235360287471"},
		{"2", 28, "7.389056098930650227230427461"},
		{"-1", 28, "0.3678794411714423215955237702"},
		{"0.5", 28, "1.648721270700128146848650788"},
		{"10", 28, "22026.46579480671651695790065"},
		{"-10", 28, "0.00004539992976248485153559151556"},
		{"100", 28, "2.688117141816135448412625552E+43"},
		{"0.00001", 28, "1.000010000050000166667083334"},
		{"1E-30", 28, "1.000000000000000000000000000"},
		{"6.25", 28, "518.0128246683420259396885222"},
		{"-0.75", 28, "0.4723665527410147071380465509"},
		{"2", 10, "7.389056099"},
		{"1", 50, "2.7182818284590452353602874713526624977572470937000"},
	}
	for _, c := range cases {
		ctx := Defaultcontext()
		ctx.Prec = c.prec
		st := uint32(0)
		a := QsetStringExact(c.in, &st)
		r := Qexp(&a, &ctx, &st)
		got := ToSci(&r, true, nil)
		if got != c.want {
			t.Errorf("exp(%s) prec=%d: got %s want %s (status %#x)", c.in, c.prec, got, c.want, st)
		}
	}
}

func TestLnLog10(t *testing.T) {
	cases := [][3]string{
		{"2", "0.6931471805599453094172321215", "0.3010299956639811952137388947"},
		{"10", "2.302585092994045684017991455", "1"},
		{"100", "4.605170185988091368035982909", "2"},
		{"0.5", "-0.6931471805599453094172321215", "-0.3010299956639811952137388947"},
		{"0.1", "-2.302585092994045684017991455", "-1"},
	}
	for _, c := range cases {
		ctx := Defaultcontext()
		st := uint32(0)
		a := QsetStringExact(c[0], &st)
		r := Qln(&a, &ctx, &st)
		if got := ToSci(&r, true, nil); got != c[1] {
			t.Errorf("ln(%s): got %s want %s (status %#x)", c[0], got, c[1], st)
		}
		st = 0
		r = Qlog10(&a, &ctx, &st)
		if got := ToSci(&r, true, nil); got != c[2] {
			t.Errorf("log10(%s): got %s want %s (status %#x)", c[0], got, c[2], st)
		}
	}
}

func TestPow(t *testing.T) {
	cases := [][3]string{
		{"2", "10", "1024"},
		{"2", "0.5", "1.414213562373095048801688724"},
		{"2", "-3", "0.125"},
		{"10", "5", "100000"},
		{"2", "100", "1.267650600228229401496703205E+30"},
		{"4", "0.5", "2.000000000000000000000000000"},
		{"2", "0", "1"},
		{"3", "-7", "0.0004572473708276177411979881116"},
		{"1.000", "3", "1.000000000"},
	}
	for _, c := range cases {
		ctx := Defaultcontext()
		st := uint32(0)
		a := QsetStringExact(c[0], &st)
		b := QsetStringExact(c[1], &st)
		st = 0
		r := Qpow(&a, &b, &ctx, &st)
		if got := ToSci(&r, true, nil); got != c[2] {
			t.Errorf("pow(%s,%s): got %s want %s (status %#x)", c[0], c[1], got, c[2], st)
		}
	}
}

func TestNextPlusInf(t *testing.T) {
	ctx := Defaultcontext()
	ctx.Prec = 9
	st := uint32(0)
	a := QsetStringExact("-Infinity", &st)
	r := QnextPlus(&a, &ctx, &st)
	if got := ToSci(&r, true, nil); got != "-9.99999999E+999999" {
		t.Errorf("nextplus(-inf): got %s exp=%d flags=%#x", got, r.Exp, r.Flags)
	}
}

func TestRemNearFlags(t *testing.T) {
	ctx := Defaultcontext()
	ctx.Prec = 9
	st := uint32(0)
	a := QsetStringExact("0.5", &st)
	b := QsetStringExact("0.5000000001", &st)
	st = 0
	r := QremNear(&a, &b, &ctx, &st)
	t.Logf("result %s status %#x", ToSci(&r, true, nil), st)
	if st != 0 {
		t.Errorf("unexpected status %#x", st)
	}
	// also test plain qrem for flag pollution
	st = 0
	r = Qrem(&a, &b, &ctx, &st)
	t.Logf("qrem result %s status %#x", ToSci(&r, true, nil), st)
}

func TestRemNearTrace(t *testing.T) {
	ctx := Defaultcontext()
	ctx.Prec = 9
	st := uint32(0)
	a := QsetStringExact("0.5", &st)
	b := QsetStringExact("0.5000000001", &st)
	st = 0
	q, r := Qdivmod(&a, &b, &ctx, &st)
	t.Logf("after divmod: q=%s r=%s status %#x", ToSci(&q, true, nil), ToSci(&r, true, nil), st)
	wctx := Maxcontext()
	q2 := Qsub(&r, &b, &wctx, &wctx.Status)
	t.Logf("q2 = %s wstatus %#x", ToSci(&q2, true, nil), wctx.Status)
	st2 := uint32(0)
	fin := Qfinalize(q2, &ctx, &st2)
	t.Logf("finalized %s status %#x", ToSci(&fin, true, nil), st2)
}

func TestNanDigits(t *testing.T) {
	st := uint32(0)
	a := QsetStringExact("NaN", &st)
	t.Logf("NaN: digits=%d coeff-zero=%v str=%s", a.Digits, a.Coeff.isZero(), ToSci(&a, true, nil))
	b := QsetStringExact("NaN0", &st)
	t.Logf("NaN0: digits=%d str=%s", b.Digits, ToSci(&b, true, nil))
	c := QsetStringExact("NaN123", &st)
	t.Logf("NaN123: digits=%d str=%s", c.Digits, ToSci(&c, true, nil))
}

func TestPowmodHuge(t *testing.T) {
	ctx := Context{Prec: 9, Emax: 999999, Emin: -999999, Round: MPD_ROUND_HALF_EVEN}
	st := uint32(0)
	a := QsetStringExact("1.23E+123456791", &st)
	e := QsetStringExact("10123898", &st)
	m := QsetStringExact("17291065", &st)
	st = 0
	r := Qpowmod(&a, &e, &m, &ctx, &st)
	t.Logf("powmod: %s status %#x", ToSci(&r, true, nil), st)
}

func TestFormat(t *testing.T) {
	ctx := Defaultcontext()
	cases := [][3]string{
		{"12.34", "", "12.34"},
		{"12.34", ".2f", "12.34"},
		{"12.345", ".2f", "12.34"},
		{"12.345", "010.2f", "0000012.34"},
		{"1234.5", ",.2f", "1,234.50"},
		{"-12.34", "+.1e", "-1.2e+1"},
		{"12.34", ".3E", "1.234E+1"},
		{"0.000012345", ".2g", "0.000012"},
		{"123456", ".2g", "1.2e+5"},
		{"1", "5", "    1"},
		{"1", "<5", "1    "},
		{"1", "^6", "  1   "},
		{"-1", "=6", "-    1"},
		{"0.5", ".2%", "50.00%"},
		{"Inf", "f", "Infinity"},
		{"-Inf", "10f", " -Infinity"},
		{"NaN", "010f", "       NaN"},
		{"1234567", ",f", "1,234,567"},
	}
	for _, c := range cases {
		st := uint32(0)
		a := QsetStringExact(c[0], &st)
		spec, ok := ParseFmtStr(c[1], 1, ".", "", "")
		if !ok {
			t.Errorf("parse %q failed", c[1])
			continue
		}
		st = 0
		got, ok2 := QformatSpec(&a, &spec, &ctx, &st)
		if !ok2 {
			t.Errorf("format(%s, %q) error status %#x", c[0], c[1], st)
			continue
		}
		if got != c[2] {
			t.Errorf("format(%s, %q): got %q want %q", c[0], c[1], got, c[2])
		}
	}
}
