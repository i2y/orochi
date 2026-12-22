// Package complexarith has the products and quotients of complex numbers of
// Objects/complexobject.c of CPython 3.15.3, which complex and the
// compiler's constant folding share.
//
// orochi: a C compiler may contract a*b+c within one expression into a
// fused multiply-add, and so may Go: internal/vm/complexobject.go says why
// some products are converted with float64().
package complexarith

import "math"

// Complex is Py_complex.
type Complex struct{ Real, Imag float64 }

var nan = math.Float64frombits(0x7ff8000000000000) // Py_NAN

func isfinite(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) }

// Prod is _Py_c_prod, of the complex numbers a+bj and c+dj.
// orochi: it takes and returns the parts, so that the function of
// internal/vm that calls it can be inlined.
func Prod(a, b, c, d float64) (re, im float64) {
	ac, bd, ad, bc := float64(a*c), float64(b*d), float64(a*d), float64(b*c)
	r := Complex{ac - bd, ad + bc}

	// Recover infinities that computed as nan+nanj. See e.g. the C11,
	// Annex G.5.1, routine _Cmultd().
	if math.IsNaN(r.Real) && math.IsNaN(r.Imag) {
		recalc := false

		if math.IsInf(a, 0) || math.IsInf(b, 0) { // z is infinite
			// "Box" the infinity and change nans in the other factor to 0
			a = math.Copysign(boxInf(a), a)
			b = math.Copysign(boxInf(b), b)
			if math.IsNaN(c) {
				c = math.Copysign(0.0, c)
			}
			if math.IsNaN(d) {
				d = math.Copysign(0.0, d)
			}
			recalc = true
		}
		if math.IsInf(c, 0) || math.IsInf(d, 0) { // w is infinite
			// "Box" the infinity and change nans in the other factor to 0
			c = math.Copysign(boxInf(c), c)
			d = math.Copysign(boxInf(d), d)
			if math.IsNaN(a) {
				a = math.Copysign(0.0, a)
			}
			if math.IsNaN(b) {
				b = math.Copysign(0.0, b)
			}
			recalc = true
		}
		if !recalc && (math.IsInf(ac, 0) || math.IsInf(bd, 0) || math.IsInf(ad, 0) || math.IsInf(bc, 0)) {
			// Recover infinities from overflow by changing nans to 0
			if math.IsNaN(a) {
				a = math.Copysign(0.0, a)
			}
			if math.IsNaN(b) {
				b = math.Copysign(0.0, b)
			}
			if math.IsNaN(c) {
				c = math.Copysign(0.0, c)
			}
			if math.IsNaN(d) {
				d = math.Copysign(0.0, d)
			}
			recalc = true
		}
		if recalc {
			r.Real = math.Inf(1) * (a*c - b*d)
			r.Imag = math.Inf(1) * (a*d + b*c)
		}
	}

	return r.Real, r.Imag
}

// boxInf is C's "isinf(x) ? 1.0 : 0.0".
func boxInf(x float64) float64 {
	if math.IsInf(x, 0) {
		return 1.0
	}
	return 0.0
}

// Quot is _Py_c_quot, a / b for a = ar+ai*j and b = br+bi*j; ok is false on
// a division by zero, C's EDOM.
// orochi: it takes and returns the parts, as Prod does.
func Quot(ar, ai, br, bi float64) (re, im float64, ok bool) {
	var r Complex
	a, b := Complex{ar, ai}, Complex{br, bi}

	// This was the original algorithm. It's grossly prone to spurious
	// overflow and underflow errors. It also merrily divides by 0 despite
	// checking for that(!). The code still serves a doc purpose here, as
	// the algorithm following is a simple by-cases transformation of this
	// one:
	//
	// Complex r;
	// double d = b.Real*b.Real + b.Imag*b.Imag;
	// if (d == 0.)
	//     errno = EDOM;
	// r.Real = (a.Real*b.Real + a.Imag*b.Imag)/d;
	// r.Imag = (a.Imag*b.Real - a.Real*b.Imag)/d;
	// return r;

	// This algorithm is better, and is pretty obvious: first divide the
	// numerators and denominator by whichever of {b.Real, b.Imag} has
	// larger magnitude. The earliest reference I found was to CACM
	// Algorithm 116 (Complex Division, Robert L. Smith, Stanford
	// University).
	abs_breal := b.Real
	if b.Real < 0 {
		abs_breal = -b.Real
	}
	abs_bimag := b.Imag
	if b.Imag < 0 {
		abs_bimag = -b.Imag
	}

	if abs_breal >= abs_bimag {
		// divide tops and bottom by b.Real
		if abs_breal == 0.0 {
			return 0.0, 0.0, false
		} else {
			ratio := b.Imag / b.Real
			denom := b.Real + b.Imag*ratio
			r.Real = (a.Real + a.Imag*ratio) / denom
			r.Imag = (a.Imag - a.Real*ratio) / denom
		}
	} else if abs_bimag >= abs_breal {
		// divide tops and bottom by b.Imag
		ratio := b.Real / b.Imag
		denom := b.Real*ratio + b.Imag
		r.Real = (a.Real*ratio + a.Imag) / denom
		r.Imag = (a.Imag*ratio - a.Real) / denom
	} else {
		// At least one of b.Real or b.Imag is a NaN
		r.Real, r.Imag = nan, nan
	}

	// Recover infinities and zeros that computed as nan+nanj. See e.g.
	// the C11, Annex G.5.2, routine _Cdivd().
	if math.IsNaN(r.Real) && math.IsNaN(r.Imag) {
		if (math.IsInf(a.Real, 0) || math.IsInf(a.Imag, 0)) &&
			isfinite(b.Real) && isfinite(b.Imag) {
			x := math.Copysign(boxInf(a.Real), a.Real)
			y := math.Copysign(boxInf(a.Imag), a.Imag)
			r.Real = math.Inf(1) * (x*b.Real + y*b.Imag)
			r.Imag = math.Inf(1) * (y*b.Real - x*b.Imag)
		} else if (math.IsInf(abs_breal, 0) || math.IsInf(abs_bimag, 0)) &&
			isfinite(a.Real) && isfinite(a.Imag) {
			x := math.Copysign(boxInf(b.Real), b.Real)
			y := math.Copysign(boxInf(b.Imag), b.Imag)
			r.Real = 0.0 * (a.Real*x + a.Imag*y)
			r.Imag = 0.0 * (a.Imag*x - a.Real*y)
		}
	}

	return r.Real, r.Imag, true
}

// RealQuot is an equivalent of Quot() function, when 1st argument
// is real.
func RealQuot(a float64, b Complex) (r Complex, ok bool) {
	abs_breal := b.Real
	if b.Real < 0 {
		abs_breal = -b.Real
	}
	abs_bimag := b.Imag
	if b.Imag < 0 {
		abs_bimag = -b.Imag
	}

	if abs_breal >= abs_bimag {
		if abs_breal == 0.0 {
			return Complex{0, 0}, false
		} else {
			ratio := b.Imag / b.Real
			denom := b.Real + b.Imag*ratio
			r.Real = a / denom
			r.Imag = (-a * ratio) / denom
		}
	} else if abs_bimag >= abs_breal {
		ratio := b.Real / b.Imag
		denom := b.Real*ratio + b.Imag
		r.Real = (a * ratio) / denom
		r.Imag = (-a) / denom
	} else {
		r.Real, r.Imag = nan, nan
	}

	if math.IsNaN(r.Real) && math.IsNaN(r.Imag) && isfinite(a) &&
		(math.IsInf(abs_breal, 0) || math.IsInf(abs_bimag, 0)) {
		x := math.Copysign(boxInf(b.Real), b.Real)
		y := math.Copysign(boxInf(b.Imag), b.Imag)
		r.Real = 0.0 * (a * x)
		r.Imag = 0.0 * (-a * y)
	}

	return r, true
}

func powu(x Complex, n int64) Complex {
	var mask int64 = 1
	r := Complex{1, 0}
	p := x
	for mask > 0 && n >= mask {
		if n&mask != 0 {
			r.Real, r.Imag = Prod(r.Real, r.Imag, p.Real, p.Imag)
		}
		mask <<= 1
		p.Real, p.Imag = Prod(p.Real, p.Imag, p.Real, p.Imag)
	}
	return r
}

// Powi is c_powi.
func Powi(x Complex, n int64) (r Complex, ok bool) {
	if n > 0 {
		return powu(x, n), true
	}
	r = powu(x, -n)
	r.Real, r.Imag, ok = Quot(1.0, 0.0, r.Real, r.Imag)
	return r, ok
}
