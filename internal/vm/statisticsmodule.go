// Translates Modules/_statisticsmodule.c of CPython 3.14.6 with
// Modules/clinic/_statisticsmodule.c.h: the built-in module _statistics,
// the accelerators of the statistics module.
//
// orochi: how this differs from CPython:
//   - The Horner sums are C's expressions with the operations in C's
//     order. Where clang contracts a product and an addition or
//     subtraction of one expression into a fused multiply-add (CPython's
//     arm64 builds), Go fuses the same expressions on the same
//     architectures, and does not fuse them on amd64, as the hardware of a
//     baseline x86-64 C build has no fused multiply-add. Each expression
//     is one Go statement, as it is in C.
//   - log and sqrt are libm.go's correctly rounded libm_log and libm_sqrt.
//     macOS's arm64 libm is not correctly rounded for log (see the top
//     comments of libm.go), so a result can differ from CPython's on macOS
//     by an ulp where the log of the tail differs.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

/* statistics accelerator C extension: _statistics module. */

package vm

import "math"

/*[clinic input]
module _statistics

[clinic start generated code]*/

/*
 * There is no closed-form solution to the inverse CDF for the normal
 * distribution, so we use a rational approximation instead:
 * Wichura, M.J. (1988). "Algorithm AS241: The Percentage Points of the
 * Normal Distribution".  Applied Statistics. Blackwell Publishing. 37
 * (3): 477–484. doi:10.2307/2347330. JSTOR 2347330.
 */

// _statistics__normal_dist_inv_cdf__doc__ is the doc of _normal_dist_inv_cdf.
const _statistics__normal_dist_inv_cdf__doc__ = "_normal_dist_inv_cdf($module, p, mu, sigma, /)\n" +
	"--\n" +
	"\n"

// _statistics__normal_dist_inv_cdf is the parsing of _normal_dist_inv_cdf's
// arguments that Argument Clinic generates.
func _statistics__normal_dist_inv_cdf(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var p, mu, sigma float64
	var _return_value float64

	if nargs != 3 {
		PyErr_Format(ts, PyExc_TypeError, "_normal_dist_inv_cdf expected 3 arguments, got %zd", nargs)
		goto exit
	}
	p = PyFloat_AsDouble(ts, args[0])
	if p == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	mu = PyFloat_AsDouble(ts, args[1])
	if mu == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	sigma = PyFloat_AsDouble(ts, args[2])
	if sigma == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = _statistics__normal_dist_inv_cdf_impl(ts, module, p, mu, sigma)
	if _return_value == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyFloat_FromDouble(_return_value)

exit:
	return return_value
}

/*[clinic input]
_statistics._normal_dist_inv_cdf -> double
   p: double
   mu: double
   sigma: double
   /
[clinic start generated code]*/

func _statistics__normal_dist_inv_cdf_impl(ts *ThreadState, module Value, p, mu, sigma float64) float64 {
	var q, num, den, r, x float64
	if p <= 0.0 || p >= 1.0 {
		goto error
	}

	q = p - 0.5
	if math.Abs(q) <= 0.425 {
		r = 0.180625 - q*q
		// Hash sum-55.8831928806149014439
		num = (((((((2.5090809287301226727e+3*r+
			3.3430575583588128105e+4)*r+
			6.7265770927008700853e+4)*r+
			4.5921953931549871457e+4)*r+
			1.3731693765509461125e+4)*r+
			1.9715909503065514427e+3)*r+
			1.3314166789178437745e+2)*r +
			3.3871328727963666080e+0) * q
		den = (((((((5.2264952788528545610e+3*r+
			2.8729085735721942674e+4)*r+
			3.9307895800092710610e+4)*r+
			2.1213794301586595867e+4)*r+
			5.3941960214247511077e+3)*r+
			6.8718700749205790830e+2)*r+
			4.2313330701600911252e+1)*r +
			1.0)
		if den == 0.0 {
			goto error
		}
		x = num / den
		return mu + (x * sigma)
	}
	if q <= 0.0 {
		r = p
	} else {
		r = 1.0 - p
	}
	if r <= 0.0 || r >= 1.0 {
		goto error
	}
	r = libm_sqrt(-libm_log(r))
	if r <= 5.0 {
		r = r - 1.6
		// Hash sum-49.33206503301610289036
		num = (((((((7.74545014278341407640e-4*r+
			2.27238449892691845833e-2)*r+
			2.41780725177450611770e-1)*r+
			1.27045825245236838258e+0)*r+
			3.64784832476320460504e+0)*r+
			5.76949722146069140550e+0)*r+
			4.63033784615654529590e+0)*r +
			1.42343711074968357734e+0)
		den = (((((((1.05075007164441684324e-9*r+
			5.47593808499534494600e-4)*r+
			1.51986665636164571966e-2)*r+
			1.48103976427480074590e-1)*r+
			6.89767334985100004550e-1)*r+
			1.67638483018380384940e+0)*r+
			2.05319162663775882187e+0)*r +
			1.0)
	} else {
		r -= 5.0
		// Hash sum-47.52583317549289671629
		num = (((((((2.01033439929228813265e-7*r+
			2.71155556874348757815e-5)*r+
			1.24266094738807843860e-3)*r+
			2.65321895265761230930e-2)*r+
			2.96560571828504891230e-1)*r+
			1.78482653991729133580e+0)*r+
			5.46378491116411436990e+0)*r +
			6.65790464350110377720e+0)
		den = (((((((2.04426310338993978564e-15*r+
			1.42151175831644588870e-7)*r+
			1.84631831751005468180e-5)*r+
			7.86869131145613259100e-4)*r+
			1.48753612908506148525e-2)*r+
			1.36929880922735805310e-1)*r+
			5.99832206555887937690e-1)*r +
			1.0)
	}
	if den == 0.0 {
		goto error
	}
	x = num / den
	if q < 0.0 {
		x = -x
	}
	return mu + (x * sigma)

error:
	PyErr_SetString(ts, PyExc_ValueError, "inv_cdf undefined for these parameters")
	return -1.0
}

// statistics_methods are the functions of the _statistics module.
var statistics_methods = []PyMethodDef{
	{MlName: "_normal_dist_inv_cdf", MlMeth: methFastcall(_statistics__normal_dist_inv_cdf), MlFlags: METH_FASTCALL,
		MlDoc: _statistics__normal_dist_inv_cdf__doc__},
}

const statistics_doc = "Accelerators for the statistics module.\n"

// _statisticsmodule is the definition of the _statistics module.
var _statisticsmodule = PyModuleDef{
	MName:    "_statistics",
	MDoc:     statistics_doc,
	MMethods: statistics_methods,
}

// PyInit__statistics makes the _statistics module.
func PyInit__statistics(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_statisticsmodule)
}

func init() {
	PyImport_AppendInittab("_statistics", PyInit__statistics)
}
