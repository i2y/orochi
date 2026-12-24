// What a decimal.Decimal holds, for Go packages outside internal/vm. The
// functions take an exact Decimal (PyDec_CheckExact), whose methods Python
// code cannot replace.

package vm

// PyDec_IsFinite is v.is_finite().
func PyDec_IsFinite(v Value) bool { return asDecimal(v).dec.Isfinite() }

// PyDec_Digits returns the digits of the coefficient and the exponent that
// v.as_tuple() has. v is finite.
func PyDec_Digits(v Value) (digits string, exponent int64) {
	d := &asDecimal(v).dec
	return d.CoeffString(nil), d.Exp
}

// PyDec_IsSigned is v.is_signed().
func PyDec_IsSigned(v Value) bool { return asDecimal(v).dec.Isnegative() }
