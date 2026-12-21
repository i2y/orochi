// Decimal module docstrings, transcribed from Modules/_decimal/clinic/_decimal.c.h.
package vm

const doc__decimal = "C decimal arithmetic module"

const (
	_decimal_Context_Etiny__doc__ = "Etiny($self, /)\n" +
		"--\n" +
		"\n" +
		"Return a value equal to Emin - prec + 1.\n" +
		"\n" +
		"This is the minimum exponent value for subnormal results.  When\n" +
		"underflow occurs, the exponent is set to Etiny."
	_decimal_Context_Etop__doc__ = "Etop($self, /)\n" +
		"--\n" +
		"\n" +
		"Return a value equal to Emax - prec + 1.\n" +
		"\n" +
		"This is the maximum exponent if the _clamp field of the context is\n" +
		"set to 1 (IEEE clamp mode).  Etop() must not be negative."
	_decimal_Context_clear_traps__doc__ = "clear_traps($self, /)\n" +
		"--\n" +
		"\n" +
		"Set all traps to False."
	_decimal_Context_clear_flags__doc__ = "clear_flags($self, /)\n" +
		"--\n" +
		"\n" +
		"Reset all flags to False."
	context_init__doc__ = "Context(prec=None, rounding=None, Emin=None, Emax=None, capitals=None,\n" +
		"        clamp=None, flags=None, traps=None)\n" +
		"--\n" +
		"\n" +
		"Create context.\n" +
		"\n" +
		"The context affects almost all operations and controls rounding,\n" +
		"Over/Underflow, raising of exceptions and much more.  A new context\n" +
		"can be constructed as follows:\n" +
		"\n" +
		"    >>> c = Context(prec=28, Emin=-425000000, Emax=425000000,\n" +
		"    ...             rounding=ROUND_HALF_EVEN, capitals=1, clamp=1,\n" +
		"    ...             traps=[InvalidOperation, DivisionByZero, Overflow],\n" +
		"    ...             flags=[])\n" +
		"    >>>"
	_decimal_IEEEContext__doc__ = "IEEEContext($module, bits, /)\n" +
		"--\n" +
		"\n" +
		"Return a context, initialized as one of the IEEE interchange formats.\n" +
		"\n" +
		"The argument must be a multiple of 32 and less than\n" +
		"IEEE_CONTEXT_MAX_BITS."
	_decimal_Context_copy__doc__ = "copy($self, /)\n" +
		"--\n" +
		"\n" +
		"Return a duplicate of the context."
	_decimal_Context___copy____doc__ = "__copy__($self, /)\n" +
		"--\n" +
		"\n"
	_decimal_Context___reduce____doc__ = "__reduce__($self, /)\n" +
		"--\n" +
		"\n"
	_decimal_getcontext__doc__ = "getcontext($module, /)\n" +
		"--\n" +
		"\n" +
		"Get the current default context."
	_decimal_setcontext__doc__ = "setcontext($module, context, /)\n" +
		"--\n" +
		"\n" +
		"Set a new default context."
	_decimal_localcontext__doc__ = "localcontext($module, /, ctx=None, **kwargs)\n" +
		"--\n" +
		"\n" +
		"Return a context manager for a copy of the supplied context.\n" +
		"\n" +
		"That will set the default context to a copy of ctx on entry to the\n" +
		"with-statement and restore the previous default context when exiting\n" +
		"the with-statement. If no context is specified, a copy of the current\n" +
		"default context is used."
	_decimal_Decimal_from_float__doc__ = "from_float($type, f, /)\n" +
		"--\n" +
		"\n" +
		"Class method that converts a float to a decimal number, exactly.\n" +
		"\n" +
		"Since 0.1 is not exactly representable in binary floating point,\n" +
		"Decimal.from_float(0.1) is not the same as Decimal('0.1').\n" +
		"\n" +
		"    >>> Decimal.from_float(0.1)\n" +
		"    Decimal('0.1000000000000000055511151231257827021181583404541015625')\n" +
		"    >>> Decimal.from_float(float('nan'))\n" +
		"    Decimal('NaN')\n" +
		"    >>> Decimal.from_float(float('inf'))\n" +
		"    Decimal('Infinity')\n" +
		"    >>> Decimal.from_float(float('-inf'))\n" +
		"    Decimal('-Infinity')"
	_decimal_Decimal_from_number__doc__ = "from_number($type, number, /)\n" +
		"--\n" +
		"\n" +
		"Class method that converts a real number to a decimal number, exactly.\n" +
		"\n" +
		"    >>> Decimal.from_number(314)              # int\n" +
		"    Decimal('314')\n" +
		"    >>> Decimal.from_number(0.1)              # float\n" +
		"    Decimal('0.1000000000000000055511151231257827021181583404541015625')\n" +
		"    >>> Decimal.from_number(Decimal('3.14'))  # another decimal instance\n" +
		"    Decimal('3.14')"
	_decimal_Context_create_decimal_from_float__doc__ = "create_decimal_from_float($self, f, /)\n" +
		"--\n" +
		"\n" +
		"Create a new Decimal instance from float f.\n" +
		"\n" +
		"Unlike the Decimal.from_float() class method, this function observes\n" +
		"the context limits."
	dec_new__doc__ = "Decimal(value='0', context=None)\n" +
		"--\n" +
		"\n" +
		"Construct a new Decimal object.\n" +
		"\n" +
		"value can be an integer, string, tuple, or another Decimal object.  If\n" +
		"no value is given, return Decimal('0'). The context does not affect\n" +
		"the conversion and is only passed to determine if the InvalidOperation\n" +
		"trap is active."
	_decimal_Context_create_decimal__doc__ = "create_decimal($self, num='0', /)\n" +
		"--\n" +
		"\n" +
		"Create a new Decimal instance from num, using self as the context.\n" +
		"\n" +
		"Unlike the Decimal constructor, this function observes the context\n" +
		"limits."
	_decimal_Decimal___format____doc__ = "__format__($self, format_spec, override=<unrepresentable>, /)\n" +
		"--\n" +
		"\n" +
		"Formats the Decimal according to format_spec."
	_decimal_Decimal_as_integer_ratio__doc__ = "as_integer_ratio($self, /)\n" +
		"--\n" +
		"\n" +
		"Return a pair of integers whose ratio is exactly equal to the original.\n" +
		"\n" +
		"The ratio is in lowest terms and with a positive denominator.\n" +
		"Raise OverflowError on infinities and a ValueError on NaNs."
	_decimal_Decimal_to_integral_value__doc__ = "to_integral_value($self, /, rounding=None, context=None)\n" +
		"--\n" +
		"\n" +
		"Round to the nearest integer without signaling Inexact or Rounded.\n" +
		"\n" +
		"The rounding mode is determined by the rounding parameter if given,\n" +
		"else by the given context. If neither parameter is given, then the\n" +
		"rounding mode of the current default context is used."
	_decimal_Decimal_to_integral__doc__ = "to_integral($self, /, rounding=None, context=None)\n" +
		"--\n" +
		"\n" +
		"Identical to the to_integral_value() method.\n" +
		"\n" +
		"The to_integral() name has been kept for compatibility with older\n" +
		"versions."
	_decimal_Decimal_to_integral_exact__doc__ = "to_integral_exact($self, /, rounding=None, context=None)\n" +
		"--\n" +
		"\n" +
		"Round to the nearest integer.\n" +
		"\n" +
		"This method signals Inexact or Rounded as appropriate if rounding\n" +
		"occurs.  The rounding mode is determined by the rounding parameter\n" +
		"if given, else by the given context.  If neither parameter is given,\n" +
		"then the rounding mode of the current default context is used."
	_decimal_Decimal___round____doc__ = "__round__($self, ndigits=<unrepresentable>, /)\n" +
		"--\n" +
		"\n" +
		"Return the Integral closest to self, rounding half toward even."
	_decimal_Decimal_as_tuple__doc__ = "as_tuple($self, /)\n" +
		"--\n" +
		"\n" +
		"Return a tuple representation of the number."
	_decimal_Decimal_exp__doc__ = "exp($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the value of the (natural) exponential function e**x.\n" +
		"\n" +
		"The function always uses the ROUND_HALF_EVEN mode and the result is\n" +
		"correctly rounded."
	_decimal_Decimal_ln__doc__ = "ln($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the natural (base e) logarithm of the operand.\n" +
		"\n" +
		"The function always uses the ROUND_HALF_EVEN mode and the result is\n" +
		"correctly rounded."
	_decimal_Decimal_log10__doc__ = "log10($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the base ten logarithm of the operand.\n" +
		"\n" +
		"The function always uses the ROUND_HALF_EVEN mode and the result is\n" +
		"correctly rounded."
	_decimal_Decimal_next_minus__doc__ = "next_minus($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Returns the largest representable number smaller than itself."
	_decimal_Decimal_next_plus__doc__ = "next_plus($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Returns the smallest representable number larger than itself."
	_decimal_Decimal_normalize__doc__ = "normalize($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Normalize the number by stripping trailing 0s\n" +
		"\n" +
		"This also change anything equal to 0 to 0e0.  Used for producing\n" +
		"canonical values for members of an equivalence class.  For example,\n" +
		"Decimal('32.100') and Decimal('0.321000e+2') both normalize to\n" +
		"the equivalent value Decimal('32.1')."
	_decimal_Decimal_sqrt__doc__ = "sqrt($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the square root of the argument to full precision.\n" +
		"\n" +
		"The result is correctly rounded using the ROUND_HALF_EVEN rounding\n" +
		"mode."
	_decimal_Decimal_compare__doc__ = "compare($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Compare self to other.\n" +
		"\n" +
		"Return a decimal value:\n" +
		"\n" +
		"    a or b is a NaN ==> Decimal('NaN')\n" +
		"    a < b           ==> Decimal('-1')\n" +
		"    a == b          ==> Decimal('0')\n" +
		"    a > b           ==> Decimal('1')"
	_decimal_Decimal_compare_signal__doc__ = "compare_signal($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Identical to compare, except that all NaNs signal."
	_decimal_Decimal_max__doc__ = "max($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Maximum of self and other.\n" +
		"\n" +
		"If one operand is a quiet NaN and the other is numeric, the numeric\n" +
		"operand is returned."
	_decimal_Decimal_max_mag__doc__ = "max_mag($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"As the max() method, but compares the absolute values of the operands."
	_decimal_Decimal_min__doc__ = "min($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Minimum of self and other.\n" +
		"\n" +
		"If one operand is a quiet NaN and the other is numeric, the numeric\n" +
		"operand is returned."
	_decimal_Decimal_min_mag__doc__ = "min_mag($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"As the min() method, but compares the absolute values of the operands."
	_decimal_Decimal_next_toward__doc__ = "next_toward($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Returns the number closest to self, in the direction towards other.\n" +
		"\n" +
		"If the two operands are unequal, return the number closest to the\n" +
		"first operand in the direction of the second operand.  If both\n" +
		"operands are numerically equal, return a copy of the first operand\n" +
		"with the sign set to be the same as the sign of the second operand."
	_decimal_Decimal_remainder_near__doc__ = "remainder_near($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the remainder from dividing self by other.\n" +
		"\n" +
		"This differs from self % other in that the sign of the remainder is\n" +
		"chosen so as to minimize its absolute value. More precisely, the\n" +
		"return value is self - n * other where n is the integer nearest to\n" +
		"the exact value of self / other, and if two integers are equally\n" +
		"near then the even one is chosen.\n" +
		"\n" +
		"If the result is zero then its sign will be the sign of self."
	_decimal_Decimal_fma__doc__ = "fma($self, /, other, third, context=None)\n" +
		"--\n" +
		"\n" +
		"Fused multiply-add.\n" +
		"\n" +
		"Return self*other+third with no rounding of the intermediate product\n" +
		"self*other.\n" +
		"\n" +
		"    >>> Decimal(2).fma(3, 5)\n" +
		"    Decimal('11')"
	_decimal_Decimal_is_canonical__doc__ = "is_canonical($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is canonical and False otherwise.\n" +
		"\n" +
		"Currently, a Decimal instance is always canonical, so this operation\n" +
		"always returns True."
	_decimal_Decimal_is_finite__doc__ = "is_finite($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a finite number, and False otherwise."
	_decimal_Decimal_is_infinite__doc__ = "is_infinite($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is infinite, and False otherwise."
	_decimal_Decimal_is_nan__doc__ = "is_nan($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a (quiet or signaling) NaN, else False."
	_decimal_Decimal_is_qnan__doc__ = "is_qnan($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a quiet NaN, and False otherwise."
	_decimal_Decimal_is_snan__doc__ = "is_snan($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a signaling NaN and False otherwise."
	_decimal_Decimal_is_signed__doc__ = "is_signed($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument has a negative sign and False otherwise.\n" +
		"\n" +
		"Note that both zeros and NaNs can carry signs."
	_decimal_Decimal_is_zero__doc__ = "is_zero($self, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a zero and False otherwise."
	_decimal_Decimal_is_normal__doc__ = "is_normal($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is a normal number and False otherwise.\n" +
		"\n" +
		"Normal number is a finite nonzero number, which is not subnormal."
	_decimal_Decimal_is_subnormal__doc__ = "is_subnormal($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return True if the argument is subnormal, and False otherwise.\n" +
		"\n" +
		"A number is subnormal if it is non-zero, finite, and has an adjusted\n" +
		"exponent less than Emin."
	_decimal_Decimal_adjusted__doc__ = "adjusted($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the adjusted exponent (exp + digits - 1) of the number."
	_decimal_Decimal_canonical__doc__ = "canonical($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the canonical encoding of the argument.\n" +
		"\n" +
		"Currently, the encoding of a Decimal instance is always canonical,\n" +
		"so this operation returns its argument unchanged."
	_decimal_Decimal_conjugate__doc__ = "conjugate($self, /)\n" +
		"--\n" +
		"\n" +
		"Return self."
	_decimal_Decimal_radix__doc__ = "radix($self, /)\n" +
		"--\n" +
		"\n" +
		"Return Decimal(10).\n" +
		"\n" +
		"This is the radix (base) in which the Decimal class does all its\n" +
		"arithmetic. Included for compatibility with the specification."
	_decimal_Decimal_copy_abs__doc__ = "copy_abs($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the absolute value of the argument.\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed."
	_decimal_Decimal_copy_negate__doc__ = "copy_negate($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the negation of the argument.\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed."
	_decimal_Decimal_logical_invert__doc__ = "logical_invert($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Invert all its digits.\n" +
		"\n" +
		"The self must be logical number."
	_decimal_Decimal_logb__doc__ = "logb($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the adjusted exponent of the operand as a Decimal instance.\n" +
		"\n" +
		"If the operand is a zero, then Decimal('-Infinity') is returned and\n" +
		"the DivisionByZero condition is raised.  If the operand is an\n" +
		"infinity then Decimal('Infinity') is returned."
	_decimal_Decimal_number_class__doc__ = "number_class($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Return a string describing the class of the operand.\n" +
		"\n" +
		"The returned value is one of the following ten strings:\n" +
		"\n" +
		"    * '-Infinity', indicating that the operand is negative infinity.\n" +
		"    * '-Normal', indicating that the operand is a negative normal\n" +
		"      number.\n" +
		"    * '-Subnormal', indicating that the operand is negative and\n" +
		"      subnormal.\n" +
		"    * '-Zero', indicating that the operand is a negative zero.\n" +
		"    * '+Zero', indicating that the operand is a positive zero.\n" +
		"    * '+Subnormal', indicating that the operand is positive and\n" +
		"      subnormal.\n" +
		"    * '+Normal', indicating that the operand is a positive normal\n" +
		"      number.\n" +
		"    * '+Infinity', indicating that the operand is positive infinity.\n" +
		"    * 'NaN', indicating that the operand is a quiet NaN (Not a\n" +
		"      Number).\n" +
		"    * 'sNaN', indicating that the operand is a signaling NaN."
	_decimal_Decimal_to_eng_string__doc__ = "to_eng_string($self, /, context=None)\n" +
		"--\n" +
		"\n" +
		"Convert to an engineering-type string.\n" +
		"\n" +
		"Engineering notation has an exponent which is a multiple of 3, so\n" +
		"there are up to 3 digits left of the decimal place.  For example,\n" +
		"Decimal('123E+1') is converted to Decimal('1.23E+3').\n" +
		"\n" +
		"The value of context.capitals determines whether the exponent sign\n" +
		"is lower or upper case.  Otherwise, the context does not affect the\n" +
		"operation."
	_decimal_Decimal_compare_total__doc__ = "compare_total($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Compare two operands using their abstract representation.\n" +
		"\n" +
		"Similar to the compare() method, but the result gives a total\n" +
		"ordering on Decimal instances.  Two Decimal instances with the same\n" +
		"numeric value but different representations compare unequal in this\n" +
		"ordering:\n" +
		"\n" +
		"    >>> Decimal('12.0').compare_total(Decimal('12'))\n" +
		"    Decimal('-1')\n" +
		"\n" +
		"Quiet and signaling NaNs are also included in the total ordering.\n" +
		"The result of this function is Decimal('0') if both operands have\n" +
		"the same representation, Decimal('-1') if the first operand is lower\n" +
		"in the total order than the second, and Decimal('1') if the first\n" +
		"operand is higher in the total order than the second operand.  See\n" +
		"the specification for details of the total order.\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed.  As an exception, the C\n" +
		"version may raise InvalidOperation if the second operand cannot be\n" +
		"converted exactly."
	_decimal_Decimal_compare_total_mag__doc__ = "compare_total_mag($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"As compare_total(), but ignores the sign of each operand.\n" +
		"\n" +
		"x.compare_total_mag(y) is equivalent to\n" +
		"x.copy_abs().compare_total(y.copy_abs()).\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed. As an exception, the C version\n" +
		"may raise InvalidOperation if the second operand cannot be converted\n" +
		"exactly."
	_decimal_Decimal_copy_sign__doc__ = "copy_sign($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Return a copy of *self* with the sign of *other*.\n" +
		"\n" +
		"For example:\n" +
		"\n" +
		"    >>> Decimal('2.3').copy_sign(Decimal('-1.5'))\n" +
		"    Decimal('-2.3')\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed. As an exception, the C version\n" +
		"may raise InvalidOperation if the second operand cannot be converted\n" +
		"exactly."
	_decimal_Decimal_same_quantum__doc__ = "same_quantum($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Test whether self and other have the same exponent or both are NaN.\n" +
		"\n" +
		"This operation is unaffected by context and is quiet: no flags are\n" +
		"changed and no rounding is performed. As an exception, the C version\n" +
		"may raise InvalidOperation if the second operand cannot be converted\n" +
		"exactly."
	_decimal_Decimal_logical_and__doc__ = "logical_and($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Applies an 'and' operation between self and other's digits.\n" +
		"\n" +
		"Both self and other must be logical numbers."
	_decimal_Decimal_logical_or__doc__ = "logical_or($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Applies an 'or' operation between self and other's digits.\n" +
		"\n" +
		"Both self and other must be logical numbers."
	_decimal_Decimal_logical_xor__doc__ = "logical_xor($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Applies an 'xor' operation between self and other's digits.\n" +
		"\n" +
		"Both self and other must be logical numbers."
	_decimal_Decimal_rotate__doc__ = "rotate($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Returns a rotated copy of self's digits, value-of-other times.\n" +
		"\n" +
		"The second operand must be an integer in the range -precision\n" +
		"through precision.  The absolute value of the second operand gives\n" +
		"the number of places to rotate.  If the second operand is positive\n" +
		"then rotation is to the left; otherwise rotation is to the right.\n" +
		"The coefficient of the first operand is padded on the left with\n" +
		"zeros to length precision if necessary.  The sign and exponent of\n" +
		"the first operand are unchanged."
	_decimal_Decimal_scaleb__doc__ = "scaleb($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Return the first operand with the exponent adjusted the second.\n" +
		"\n" +
		"Equivalently, return the first operand multiplied by 10**other. The\n" +
		"second operand must be an integer."
	_decimal_Decimal_shift__doc__ = "shift($self, /, other, context=None)\n" +
		"--\n" +
		"\n" +
		"Returns a shifted copy of self's digits, value-of-other times.\n" +
		"\n" +
		"The second operand must be an integer in the range -precision\n" +
		"through precision.  The absolute value of the second operand gives\n" +
		"the number of places to shift.  If the second operand is positive,\n" +
		"then the shift is to the left; otherwise the shift is to the right.\n" +
		"Digits shifted into the coefficient are zeros.  The sign and\n" +
		"exponent of the first operand are unchanged."
	_decimal_Decimal_quantize__doc__ = "quantize($self, /, exp, rounding=None, context=None)\n" +
		"--\n" +
		"\n" +
		"Quantize *self* so its exponent is the same as that of *exp*.\n" +
		"\n" +
		"Return a value equal to *self* after rounding, with the exponent\n" +
		"of *exp*.\n" +
		"\n" +
		"    >>> Decimal('1.41421356').quantize(Decimal('1.000'))\n" +
		"    Decimal('1.414')\n" +
		"\n" +
		"Unlike other operations, if the length of the coefficient after the\n" +
		"quantize operation would be greater than precision, then an\n" +
		"InvalidOperation is signaled.  This guarantees that, unless there\n" +
		"is an error condition, the quantized exponent is always equal to\n" +
		"that of the right-hand operand.\n" +
		"\n" +
		"Also unlike other operations, quantize never signals Underflow, even\n" +
		"if the result is subnormal and inexact.\n" +
		"\n" +
		"If the exponent of the second operand is larger than that of the\n" +
		"first, then rounding may be necessary.  In this case, the rounding\n" +
		"mode is determined by the rounding argument if given, else by the\n" +
		"given context argument; if neither argument is given, the rounding\n" +
		"mode of the current thread's context is used."
	_decimal_Decimal___ceil____doc__ = "__ceil__($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the ceiling as an Integral."
	_decimal_Decimal___complex____doc__ = "__complex__($self, /)\n" +
		"--\n" +
		"\n" +
		"Convert this value to exact type complex."
	_decimal_Decimal___copy____doc__ = "__copy__($self, /)\n" +
		"--\n" +
		"\n"
	_decimal_Decimal___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
		"--\n" +
		"\n"
	_decimal_Decimal___floor____doc__ = "__floor__($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the floor as an Integral."
	_decimal_Decimal___reduce____doc__ = "__reduce__($self, /)\n" +
		"--\n" +
		"\n" +
		"Return state information for pickling."
	_decimal_Decimal___sizeof____doc__ = "__sizeof__($self, /)\n" +
		"--\n" +
		"\n" +
		"Returns size in memory, in bytes"
	_decimal_Decimal___trunc____doc__ = "__trunc__($self, /)\n" +
		"--\n" +
		"\n" +
		"Return the Integral closest to x between 0 and x."
	_decimal_Context_abs__doc__ = "abs($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the absolute value of x."
	_decimal_Context_exp__doc__ = "exp($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return e ** x."
	_decimal_Context_ln__doc__ = "ln($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the natural (base e) logarithm of x."
	_decimal_Context_log10__doc__ = "log10($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the base 10 logarithm of x."
	_decimal_Context_minus__doc__ = "minus($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Minus corresponds to unary prefix minus in Python.\n" +
		"\n" +
		"This operation applies the context to the result."
	_decimal_Context_next_minus__doc__ = "next_minus($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the largest representable number smaller than x."
	_decimal_Context_next_plus__doc__ = "next_plus($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the smallest representable number larger than x."
	_decimal_Context_normalize__doc__ = "normalize($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Reduce x to its simplest form. Alias for reduce(x)."
	_decimal_Context_plus__doc__ = "plus($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Plus corresponds to the unary prefix plus operator in Python.\n" +
		"\n" +
		"This operation applies the context to the result."
	_decimal_Context_to_integral_value__doc__ = "to_integral_value($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Round to an integer."
	_decimal_Context_to_integral_exact__doc__ = "to_integral_exact($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Round to an integer. Signal if the result is rounded or inexact."
	_decimal_Context_to_integral__doc__ = "to_integral($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Identical to to_integral_value(x)."
	_decimal_Context_sqrt__doc__ = "sqrt($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Square root of a non-negative number to context precision."
	_decimal_Context_add__doc__ = "add($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the sum of x and y."
	_decimal_Context_compare__doc__ = "compare($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare x and y numerically."
	_decimal_Context_compare_signal__doc__ = "compare_signal($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare x and y numerically.  All NaNs signal."
	_decimal_Context_divide__doc__ = "divide($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return x divided by y."
	_decimal_Context_divide_int__doc__ = "divide_int($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return x divided by y, truncated to an integer."
	_decimal_Context_max__doc__ = "max($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare the values numerically and return the maximum."
	_decimal_Context_max_mag__doc__ = "max_mag($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare the values numerically with their sign ignored."
	_decimal_Context_min__doc__ = "min($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare the values numerically and return the minimum."
	_decimal_Context_min_mag__doc__ = "min_mag($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare the values numerically with their sign ignored."
	_decimal_Context_multiply__doc__ = "multiply($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the product of x and y."
	_decimal_Context_next_toward__doc__ = "next_toward($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the number closest to x, in the direction towards y."
	_decimal_Context_quantize__doc__ = "quantize($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return a value equal to x (rounded), having the exponent of y."
	_decimal_Context_remainder__doc__ = "remainder($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the remainder from integer division.\n" +
		"\n" +
		"The sign of the result, if non-zero, is the same as that of the\n" +
		"original dividend."
	_decimal_Context_remainder_near__doc__ = "remainder_near($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return x - y * n.\n" +
		"\n" +
		"Here n is the integer nearest the exact value of x / y (if the\n" +
		"result is 0 then its sign will be the sign of x)."
	_decimal_Context_subtract__doc__ = "subtract($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the difference between x and y."
	_decimal_Context_divmod__doc__ = "divmod($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return quotient and remainder of the division x / y."
	_decimal_Context_power__doc__ = "power($self, /, a, b, modulo=None)\n" +
		"--\n" +
		"\n" +
		"Compute a**b.\n" +
		"\n" +
		"If 'a' is negative, then 'b' must be integral. The result will be\n" +
		"inexact unless 'b' is integral and the result is finite and can be\n" +
		"expressed exactly in 'precision' digits.  In the Python version the\n" +
		"result is always correctly rounded, in the C version the result is\n" +
		"almost always correctly rounded.\n" +
		"\n" +
		"If modulo is given, compute (a**b) % modulo. The following\n" +
		"restrictions hold:\n" +
		"\n" +
		"    * all three arguments must be integral\n" +
		"    * 'b' must be nonnegative\n" +
		"    * at least one of 'a' or 'b' must be nonzero\n" +
		"    * modulo must be nonzero and less than 10**prec in absolute\n" +
		"      value"
	_decimal_Context_fma__doc__ = "fma($self, x, y, z, /)\n" +
		"--\n" +
		"\n" +
		"Return x multiplied by y, plus z."
	_decimal_Context_radix__doc__ = "radix($self, /)\n" +
		"--\n" +
		"\n" +
		"Return 10."
	_decimal_Context_is_normal__doc__ = "is_normal($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is a normal number, False otherwise."
	_decimal_Context_is_subnormal__doc__ = "is_subnormal($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is subnormal, False otherwise."
	_decimal_Context_is_finite__doc__ = "is_finite($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is finite, False otherwise."
	_decimal_Context_is_infinite__doc__ = "is_infinite($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is infinite, False otherwise."
	_decimal_Context_is_nan__doc__ = "is_nan($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is a qNaN or sNaN, False otherwise."
	_decimal_Context_is_qnan__doc__ = "is_qnan($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is a quiet NaN, False otherwise."
	_decimal_Context_is_snan__doc__ = "is_snan($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is a signaling NaN, False otherwise."
	_decimal_Context_is_signed__doc__ = "is_signed($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is negative, False otherwise."
	_decimal_Context_is_zero__doc__ = "is_zero($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is a zero, False otherwise."
	_decimal_Context_is_canonical__doc__ = "is_canonical($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return True if x is canonical, False otherwise."
	_decimal_Context__apply__doc__ = "_apply($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Apply self to Decimal x."
	_decimal_Context_apply__doc__ = "apply($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Apply self to Decimal x."
	_decimal_Context_canonical__doc__ = "canonical($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Returns the same Decimal object.\n" +
		"\n" +
		"As we do not have different encodings for the same number, the\n" +
		"received object already is in its canonical form.\n" +
		"\n" +
		">>> ExtendedContext.canonical(Decimal('2.50'))\n" +
		"Decimal('2.50')"
	_decimal_Context_copy_abs__doc__ = "copy_abs($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return a copy of x with the sign set to 0."
	_decimal_Context_copy_decimal__doc__ = "copy_decimal($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return a copy of Decimal x."
	_decimal_Context_copy_negate__doc__ = "copy_negate($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return a copy of x with the sign inverted."
	_decimal_Context_logb__doc__ = "logb($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return the exponent of the magnitude of the operand's MSD."
	_decimal_Context_logical_invert__doc__ = "logical_invert($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Invert all the digits in the operand.\n" +
		"\n" +
		"The operand must be a logical number.\n" +
		"\n" +
		"    >>> ExtendedContext.logical_invert(Decimal('0'))\n" +
		"    Decimal('111111111')\n" +
		"    >>> ExtendedContext.logical_invert(Decimal('1'))\n" +
		"    Decimal('111111110')\n" +
		"    >>> ExtendedContext.logical_invert(Decimal('111111111'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_invert(Decimal('101010101'))\n" +
		"    Decimal('10101010')\n" +
		"    >>> ExtendedContext.logical_invert(1101)\n" +
		"    Decimal('111110010')"
	_decimal_Context_number_class__doc__ = "number_class($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Return an indication of the class of x."
	_decimal_Context_to_sci_string__doc__ = "to_sci_string($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Convert a number to a string using scientific notation."
	_decimal_Context_to_eng_string__doc__ = "to_eng_string($self, x, /)\n" +
		"--\n" +
		"\n" +
		"Convert a number to a string, using engineering notation."
	_decimal_Context_compare_total__doc__ = "compare_total($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare x and y using their abstract representation."
	_decimal_Context_compare_total_mag__doc__ = "compare_total_mag($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Compare x and y using their abstract representation, ignoring sign."
	_decimal_Context_copy_sign__doc__ = "copy_sign($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Copy the sign from y to x."
	_decimal_Context_logical_and__doc__ = "logical_and($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Applies the logical operation 'and' between each operand's digits.\n" +
		"\n" +
		"The operands must be both logical numbers.\n" +
		"\n" +
		"    >>> ExtendedContext.logical_and(Decimal('0'), Decimal('0'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_and(Decimal('0'), Decimal('1'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_and(Decimal('1'), Decimal('0'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_and(Decimal('1'), Decimal('1'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_and(Decimal('1100'), Decimal('1010'))\n" +
		"    Decimal('1000')\n" +
		"    >>> ExtendedContext.logical_and(Decimal('1111'), Decimal('10'))\n" +
		"    Decimal('10')\n" +
		"    >>> ExtendedContext.logical_and(110, 1101)\n" +
		"    Decimal('100')\n" +
		"    >>> ExtendedContext.logical_and(Decimal(110), 1101)\n" +
		"    Decimal('100')\n" +
		"    >>> ExtendedContext.logical_and(110, Decimal(1101))\n" +
		"    Decimal('100')"
	_decimal_Context_logical_or__doc__ = "logical_or($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Applies the logical operation 'or' between each operand's digits.\n" +
		"\n" +
		"The operands must be both logical numbers.\n" +
		"\n" +
		"    >>> ExtendedContext.logical_or(Decimal('0'), Decimal('0'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_or(Decimal('0'), Decimal('1'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_or(Decimal('1'), Decimal('0'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_or(Decimal('1'), Decimal('1'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_or(Decimal('1100'), Decimal('1010'))\n" +
		"    Decimal('1110')\n" +
		"    >>> ExtendedContext.logical_or(Decimal('1110'), Decimal('10'))\n" +
		"    Decimal('1110')\n" +
		"    >>> ExtendedContext.logical_or(110, 1101)\n" +
		"    Decimal('1111')\n" +
		"    >>> ExtendedContext.logical_or(Decimal(110), 1101)\n" +
		"    Decimal('1111')\n" +
		"    >>> ExtendedContext.logical_or(110, Decimal(1101))\n" +
		"    Decimal('1111')"
	_decimal_Context_logical_xor__doc__ = "logical_xor($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Applies the logical operation 'xor' between each operand's digits.\n" +
		"\n" +
		"The operands must be both logical numbers.\n" +
		"\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('0'), Decimal('0'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('0'), Decimal('1'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('1'), Decimal('0'))\n" +
		"    Decimal('1')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('1'), Decimal('1'))\n" +
		"    Decimal('0')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('1100'), Decimal('1010'))\n" +
		"    Decimal('110')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal('1111'), Decimal('10'))\n" +
		"    Decimal('1101')\n" +
		"    >>> ExtendedContext.logical_xor(110, 1101)\n" +
		"    Decimal('1011')\n" +
		"    >>> ExtendedContext.logical_xor(Decimal(110), 1101)\n" +
		"    Decimal('1011')\n" +
		"    >>> ExtendedContext.logical_xor(110, Decimal(1101))\n" +
		"    Decimal('1011')"
	_decimal_Context_rotate__doc__ = "rotate($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return a copy of x, rotated by y places."
	_decimal_Context_scaleb__doc__ = "scaleb($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return the first operand after adding the second value to its exp."
	_decimal_Context_shift__doc__ = "shift($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return a copy of x, shifted by y places."
	_decimal_Context_same_quantum__doc__ = "same_quantum($self, x, y, /)\n" +
		"--\n" +
		"\n" +
		"Return True if the two operands have the same exponent."
)
