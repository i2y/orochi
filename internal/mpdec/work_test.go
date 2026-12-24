package mpdec

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// longOperation is an operation on numbers with about n digits.
type longOperation struct {
	name string
	max  int // the most digits that take less than about ten seconds
	run  func(o *longOperands, ctx *Context, status *uint32) string
}

type longOperands struct {
	n          int
	a, b, c, d Mpd // d has half of the digits
	bits, more Mpd // of zeros and ones
	text       string
}

func newLongOperands(r *rand.Rand, n int) *longOperands {
	number := func(n int, digits string) Mpd {
		b := make([]byte, n)
		run := r.Intn(3) // some have runs of nines or zeros, which carry
		for i := range b {
			b[i] = digits[r.Intn(len(digits))]
			if run != 0 && r.Intn(30) != 0 {
				b[i] = digits[(run-1)*(len(digits)-1)]
			}
		}
		b[0] = digits[len(digits)-1]
		st := uint32(0)
		x := QsetStringExact(string(b), &st)
		x.Exp = -int64(r.Intn(n))
		return x
	}
	o := &longOperands{n: n}
	o.a, o.b, o.c, o.d = number(n, "0123456789"), number(n-r.Intn(n/50+1), "0123456789"), number(n, "0123456789"), number(n/2+1, "0123456789")
	o.bits, o.more = number(n, "01"), number(n-1, "01")
	o.bits.Exp, o.more.Exp = 0, 0
	o.text = "-" + o.a.CoeffString(nil) + "." + o.d.CoeffString(nil) + "e-12"
	return o
}

// dividend is a with the exponent of d.
func (o *longOperands) dividend() *Mpd {
	x := o.a
	x.Exp = o.d.Exp
	return &x
}

func longOf(x Mpd) string {
	if longWithoutText {
		return ""
	}
	return ToSci(&x, true, nil)
}

// longWithoutText is set by TestWorkStops, which measures the operations: the
// text is made without a Work.
var longWithoutText bool

func longPairOf(x, y Mpd) string { return longOf(x) + " " + longOf(y) }

var longOperations = []longOperation{
	{"add", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qadd(&o.a, &o.b, c, s)) }},
	{"sub", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qsub(&o.d, &o.b, c, s)) }},
	{"mul", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qmul(&o.a, &o.b, c, s)) }},
	{"square", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qmul(&o.a, &o.a, c, s)) }},
	{"mul_short", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x := Settriple(MPD_NEG, 1234567890123456789, 5)
		return longOf(Qmul(&o.a, &x, c, s))
	}},
	{"mul_uneven", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x := o.b
		x.Coeff, _ = shiftrCoeff(nil, x.Coeff, x.Digits, x.Digits-min(x.Digits, 2000))
		return longOf(Qmul(&o.a, x.freshDigitsPtr(), c, s))
	}},
	{"div", 1 << 22, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qdiv(&o.a, &o.d, c, s)) }},
	{"div_short", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x := Settriple(MPD_NEG, 7, 5)
		return longOf(Qdiv(&o.a, &x, c, s))
	}},
	{"divmod", 1 << 22, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(Qdivmod(o.dividend(), &o.d, c, s))
	}},
	{"divmod_one_digit", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x, y := o.a, o.c
		y.Coeff.w = append([]uint64(nil), y.Coeff.w...)
		y.Coeff.w[len(y.Coeff.w)-1] = 2
		x.Exp, y.Exp = 0, 0
		y.Digits = coeffDigits(y.Coeff)
		return longPairOf(Qdivmod(&x, &y, c, s))
	}},
	{"divint", 1 << 22, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qdivint(o.dividend(), &o.d, c, s)) }},
	{"rem", 1 << 22, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qrem(o.dividend(), &o.d, c, s)) }},
	{"rem_near", 1 << 22, func(o *longOperands, c *Context, s *uint32) string { return longOf(QremNear(o.dividend(), &o.d, c, s)) }},
	{"fma", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qfma(&o.a, &o.b, &o.c, c, s)) }},
	{"sqrt", 1 << 18, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qsqrt(&o.a, c, s)) }},
	{"exp", 1 << 11, func(o *longOperands, c *Context, s *uint32) string {
		x := o.a
		x.Exp = -x.Digits + 2
		return longOf(Qexp(&x, c, s))
	}},
	{"ln", 1 << 11, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qln(&o.a, c, s)) }},
	{"log10", 1 << 11, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qlog10(&o.a, c, s)) }},
	{"pow", 1 << 11, func(o *longOperands, c *Context, s *uint32) string {
		x, y := o.a, o.b
		x.Exp, y.Exp = -x.Digits+1, -y.Digits+1
		return longOf(Qpow(&x, &y, c, s))
	}},
	{"pow_int", 1 << 18, func(o *longOperands, c *Context, s *uint32) string {
		x := Settriple(MPD_NEG, 1000003, 0)
		return longOf(Qpow(&o.a, &x, c, s))
	}},
	{"powmod", 1 << 11, func(o *longOperands, c *Context, s *uint32) string {
		x, y, z := o.a, o.b, o.d
		x.Exp, y.Exp, z.Exp = 0, 0, 0
		return longOf(Qpowmod(&x, &y, &z, c, s))
	}},
	{"compare", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x, y := o.a, o.a
		y.Coeff, _ = shiftlCoeff(nil, y.Coeff, 100)
		y.Digits += 100
		y.Exp -= 100
		r, _ := Qcompare(&x, &y, c, s)
		return fmt.Sprint(longOf(r), Qcmp(&o.a, &o.b, c.Work, s), CmpTotal(&x, &y, c.Work), CmpTotalMag(&o.d, &o.a, c.Work))
	}},
	{"max", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(Qmax(&o.a, &o.b, c, s), QminMag(&o.a, &o.b, c, s))
	}},
	{"plus", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(Qplus(&o.a, c, s), Qminus(&o.a, c, s))
	}},
	{"reduce", 1 << 30, func(o *longOperands, c *Context, s *uint32) string { return longOf(Qreduce(&o.a, c, s)) }},
	{"next", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(QnextPlus(&o.d, c, s), QnextMinus(&o.d, c, s))
	}},
	{"quantize", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x, y := Settriple(MPD_POS, 1, -7), Settriple(MPD_POS, 1, o.d.Exp-int64(o.n/3))
		return longPairOf(Qquantize(&o.a, &x, c, s), Qquantize(&o.d, &y, c, s))
	}},
	{"round", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(QroundToInt(&o.a, c, s), QroundToIntx(&o.b, c, s))
	}},
	{"shift", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		x, y := Settriple(MPD_POS, uint64(o.n/3), 0), Settriple(MPD_NEG, uint64(o.n/3), 0)
		return longPairOf(Qshift(&o.a, &x, c, s), Qshift(&o.a, &y, c, s)) + longPairOf(Qrotate(&o.a, &x, c, s), Qrotate(&o.a, &y, c, s))
	}},
	{"logical", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(Qand(&o.bits, &o.more, c, s), Qor(&o.bits, &o.more, c, s)) + longPairOf(Qxor(&o.bits, &o.more, c, s), Qinvert(&o.bits, c, s))
	}},
	{"text", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return ToSci(&o.a, true, c.Work) + ToEng(&o.b, false, c.Work)
	}},
	{"parse", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		return longPairOf(QsetString(o.text, c, s), QsetString("sNaN"+o.text[1:o.n/2], c, s))
	}},
	{"format", 1 << 30, func(o *longOperands, c *Context, s *uint32) string {
		var out strings.Builder
		x := Settriple(MPD_POS, 12345, 3)
		for _, format := range []string{",.%df", "030,.%de", "%d", "*^+%d.20%%", "0%d,.3f"} {
			spec, ok := ParseFmtStr(fmt.Sprintf(format, o.n), 1, ".", "", "")
			if !ok {
				panic(format)
			}
			for _, y := range []*Mpd{&x, &o.a} {
				text, ok := QformatSpec(y, &spec, c, s)
				fmt.Fprint(&out, text, ok)
			}
		}
		x.Exp = int64(o.n)
		spec, _ := ParseFmtStr("f", 1, ".", "", "")
		text, ok := QformatSpec(&x, &spec, c, s)
		fmt.Fprint(&out, text, ok, x.CoeffMod(1<<61-1, c.Work), o.a.CoeffMod(1<<61-1, c.Work))
		return out.String()
	}},
}

func (a Mpd) freshDigitsPtr() *Mpd {
	a = a.freshDigits()
	return &a
}

func longContext(n int) Context {
	ctx := Maxcontext()
	ctx.Prec = int64(n)
	ctx.Allcr = 1
	return ctx
}

// TestWorkResults: an operation with a Work that goes on has the result and
// the status of the one without.
func TestWorkResults(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	const piece = loopPiece * rdigits // digits
	sizes := []int{30, 100, 1000, 5000, 30000, 100000, 200000, piece - 20, piece + 20, 2*piece + 1}
	for _, op := range longOperations {
		t.Run(op.name, func(t *testing.T) {
			for _, n := range sizes {
				if n > op.max {
					break
				}
				o := newLongOperands(r, n)
				for _, prec := range []int{n + 5, n/2 + 3} {
					ctx := longContext(prec)
					ctx.Round = r.Intn(MPD_ROUND_TRUNC)
					status := uint32(0)
					want := op.run(o, &ctx, &status)
					checks, got, gotStatus := 0, "", uint32(0)
					if !Interruptible(func() bool { checks++; return true }, func(wk *Work) {
						work := ctx
						work.Work = wk
						got = op.run(o, &work, &gotStatus)
					}) {
						t.Fatal("the operation stopped")
					}
					if got != want || gotStatus != status {
						t.Errorf("%d digits, precision %d: another result after %d checks (status %#x, want %#x)", n, prec, checks, gotStatus, status)
					}
				}
			}
		})
	}
}

// TestWorkStops: each operation that takes long checks often, and ends at
// whichever check stops it.
func TestWorkStops(t *testing.T) {
	longWithoutText = true
	defer func() { longWithoutText = false }()
	r := rand.New(rand.NewSource(12))
	for _, op := range longOperations {
		t.Run(op.name, func(t *testing.T) {
			n := min(op.max, 3000000)
			o := newLongOperands(r, n)
			ctx := longContext(n)
			run := func(check func() bool) bool {
				return Interruptible(check, func(wk *Work) {
					work, status := ctx, uint32(0)
					work.Work = wk
					op.run(o, &work, &status)
				})
			}
			checks, longest := 0, time.Duration(0)
			start := time.Now()
			last := start
			if !run(func() bool {
				now := time.Now()
				longest = max(longest, now.Sub(last))
				last = now
				checks++
				return true
			}) {
				t.Fatal("the operation stopped")
			}
			took := time.Since(start)
			t.Logf("%d digits: %v, %d checks, at most %v apart", n, took, checks, longest)
			if checks == 0 {
				// A loaded machine may stop the test during a short operation.
				for range 2 {
					start := time.Now()
					run(func() bool { return true })
					took = min(took, time.Since(start))
				}
				if took >= 10*time.Millisecond {
					t.Fatalf("no check in %v", took)
				}
				return // it need not check
			}
			// A loaded machine may stop the test between two checks.
			if longest > time.Second {
				t.Errorf("%v without a check", longest)
			}
			for range 5 {
				at, seen := 1+r.Intn(checks), 0
				if run(func() bool { seen++; return seen < at }) {
					t.Errorf("the operation went on after check %d of %d", at, checks)
				}
				if seen != at {
					t.Errorf("%d checks, but it was stopped at %d", seen, at)
				}
			}
			if !fntCache.TryLock() {
				t.Fatal("the lock of the tables is held")
			}
			fntCache.Unlock()
		})
	}
}

// TestWorkPanic: a panic that is not the Work's goes on, as does one of the
// check.
func TestWorkPanic(t *testing.T) {
	for _, f := range []func(){
		func() { Interruptible(func() bool { return true }, func(wk *Work) { panic("other") }) },
		func() { Interruptible(func() bool { panic("other") }, func(wk *Work) { wk.did(2 * workPiece) }) },
	} {
		func() {
			defer func() {
				if v := recover(); v != "other" {
					t.Errorf("recovered %v", v)
				}
			}()
			f()
			t.Error("no panic")
		}()
	}
}
