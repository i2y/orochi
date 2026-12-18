// This file translates portions of numpy/_core/src/multiarray/dragon4.c from NumPy 2.5.5.
//
// Copyright (c) 2014 Ryan Juckett
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
//
// This file contains a modified version of Ryan Juckett's Dragon4
// implementation, obtained from https://www.ryanjuckett.com,
// which has been ported from C++ to C and which has
// modifications specific to printing floats in numpy.
//
// Ryan Juckett's original code was under the Zlib license; he gave numpy
// permission to include it under the MIT license instead.

package dragon4

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func mustParseFloat32(s string) float32 {
	v, err := strconv.ParseFloat(s, 32)
	if err != nil {
		panic(err)
	}
	return float32(v)
}

func mustParseFloat64(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		panic(err)
	}
	return v
}

func posOptions(unique bool, fractional bool, precision int32, minDigits int32,
	trim TrimMode, sign bool, padLeft int32, padRight int32) *Options {
	return &Options{
		Scientific:  false,
		DigitMode:   digitModeForUnique(unique),
		CutoffMode:  cutoffModeForFractional(fractional),
		Precision:   precision,
		MinDigits:   minDigits,
		Sign:        sign,
		TrimMode:    trim,
		DigitsLeft:  padLeft,
		DigitsRight: padRight,
		ExpDigits:   -1,
	}
}

func sciOptions(unique bool, precision int32, minDigits int32,
	trim TrimMode, sign bool, padLeft int32, expDigits int32) *Options {
	return &Options{
		Scientific:  true,
		DigitMode:   digitModeForUnique(unique),
		CutoffMode:  CutoffModeTotalLength,
		Precision:   precision,
		MinDigits:   minDigits,
		Sign:        sign,
		TrimMode:    trim,
		DigitsLeft:  padLeft,
		DigitsRight: -1,
		ExpDigits:   expDigits,
	}
}

func digitModeForUnique(unique bool) DigitMode {
	if unique {
		return DigitModeUnique
	}
	return DigitModeExact
}

func cutoffModeForFractional(fractional bool) CutoffMode {
	if fractional {
		return CutoffModeFractionLength
	}
	return CutoffModeTotalLength
}

// These helpers mirror the keyword defaults of numpy.format_float_positional
// and numpy.format_float_scientific.
func defaultPosOptions() *Options {
	return posOptions(true, true, -1, -1, TrimModeNone, false, -1, -1)
}

func defaultSciOptions() *Options {
	return sciOptions(true, -1, -1, TrimModeNone, false, -1, -1)
}

func exactPosOptions(precision int32) *Options {
	return posOptions(false, true, precision, -1, TrimModeNone, false, -1, -1)
}

func exactSciOptions(precision int32) *Options {
	return sciOptions(false, precision, -1, TrimModeNone, false, -1, -1)
}

func fpos32(x any, opt *Options) string {
	switch v := x.(type) {
	case string:
		return PositionalFloat32(mustParseFloat32(v), opt)
	case float32:
		return PositionalFloat32(v, opt)
	case float64:
		return PositionalFloat32(float32(v), opt)
	default:
		panic("bad fpos32 input")
	}
}

func fsci32(x any, opt *Options) string {
	switch v := x.(type) {
	case string:
		return ScientificFloat32(mustParseFloat32(v), opt)
	case float32:
		return ScientificFloat32(v, opt)
	case float64:
		return ScientificFloat32(float32(v), opt)
	default:
		panic("bad fsci32 input")
	}
}

func fpos64(x any, opt *Options) string {
	switch v := x.(type) {
	case string:
		return PositionalFloat64(mustParseFloat64(v), opt)
	case float64:
		return PositionalFloat64(v, opt)
	default:
		panic("bad fpos64 input")
	}
}

func fsci64(x any, opt *Options) string {
	switch v := x.(type) {
	case string:
		return ScientificFloat64(mustParseFloat64(v), opt)
	case float64:
		return ScientificFloat64(v, opt)
	default:
		panic("bad fsci64 input")
	}
}

func checkFormatCases(t *testing.T, cases []struct {
	name string
	got  func() string
	want string
}) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestDragon4 translates TestRealScalars.test_dragon4 from
// numpy/_core/tests/test_scalarprint.py in NumPy 2.5.5.
func TestDragon4(t *testing.T) {
	f32x := math.Float32frombits(0x7f7fffff)
	f64x := math.Float64frombits(0x7fefffffffffffff)
	a := -0x1p-97

	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"pos32 1.0", func() string { return fpos32("1.0", defaultPosOptions()) }, "1."},
		{"sci32 1.0", func() string { return fsci32("1.0", defaultSciOptions()) }, "1.e+00"},
		{"pos32 10.234", func() string { return fpos32("10.234", defaultPosOptions()) }, "10.234"},
		{"pos32 -10.234", func() string { return fpos32("-10.234", defaultPosOptions()) }, "-10.234"},
		{"sci32 10.234", func() string { return fsci32("10.234", defaultSciOptions()) }, "1.0234e+01"},
		{"sci32 -10.234", func() string { return fsci32("-10.234", defaultSciOptions()) }, "-1.0234e+01"},
		{"pos32 1000.0", func() string { return fpos32("1000.0", defaultPosOptions()) }, "1000."},
		{"pos32 1.0 precision 0", func() string {
			return fpos32("1.0", posOptions(true, true, 0, -1, TrimModeNone, false, -1, -1))
		}, "1."},
		{"sci32 1.0 precision 0", func() string {
			return fsci32("1.0", sciOptions(true, 0, -1, TrimModeNone, false, -1, -1))
		}, "1.e+00"},
		{"pos32 10.234 precision 0", func() string {
			return fpos32("10.234", posOptions(true, true, 0, -1, TrimModeNone, false, -1, -1))
		}, "10."},
		{"pos32 -10.234 precision 0", func() string {
			return fpos32("-10.234", posOptions(true, true, 0, -1, TrimModeNone, false, -1, -1))
		}, "-10."},
		{"sci32 10.234 precision 0", func() string {
			return fsci32("10.234", sciOptions(true, 0, -1, TrimModeNone, false, -1, -1))
		}, "1.e+01"},
		{"sci32 -10.234 precision 0", func() string {
			return fsci32("-10.234", sciOptions(true, 0, -1, TrimModeNone, false, -1, -1))
		}, "-1.e+01"},
		{"pos32 10.234 precision 2", func() string {
			return fpos32("10.234", posOptions(true, true, 2, -1, TrimModeNone, false, -1, -1))
		}, "10.23"},
		{"sci32 -10.234 precision 2", func() string {
			return fsci32("-10.234", sciOptions(true, 2, -1, TrimModeNone, false, -1, -1))
		}, "-1.02e+01"},
		{"sci64 9.9999999999999995e-08 exact 16", func() string {
			return fsci64("9.9999999999999995e-08", exactSciOptions(16))
		}, "9.9999999999999995e-08"},
		{"sci64 9.8813129168249309e-324 exact 16", func() string {
			return fsci64("9.8813129168249309e-324", exactSciOptions(16))
		}, "9.8813129168249309e-324"},
		{"sci64 9.9999999999999694e-311 exact 16", func() string {
			return fsci64("9.9999999999999694e-311", exactSciOptions(16))
		}, "9.9999999999999694e-311"},

		{"pos32 pi exact 10", func() string {
			return fpos32("3.14159265358979323846", exactPosOptions(10))
		}, "3.1415927410"},
		{"sci32 pi exact 10", func() string {
			return fsci32("3.14159265358979323846", exactSciOptions(10))
		}, "3.1415927410e+00"},
		{"pos64 pi exact 10", func() string {
			return fpos64("3.14159265358979323846", exactPosOptions(10))
		}, "3.1415926536"},
		{"sci64 pi exact 10", func() string {
			return fsci64("3.14159265358979323846", exactSciOptions(10))
		}, "3.1415926536e+00"},
		{"pos32 299792458 exact 5", func() string {
			return fpos32("299792458.0", exactPosOptions(5))
		}, "299792448.00000"},
		{"sci32 299792458 exact 5", func() string {
			return fsci32("299792458.0", exactSciOptions(5))
		}, "2.99792e+08"},
		{"pos64 299792458 exact 5", func() string {
			return fpos64("299792458.0", exactPosOptions(5))
		}, "299792458.00000"},
		{"sci64 299792458 exact 5", func() string {
			return fsci64("299792458.0", exactSciOptions(5))
		}, "2.99792e+08"},
		{"pos32 pi exact 25", func() string {
			return fpos32("3.14159265358979323846", exactPosOptions(25))
		}, "3.1415927410125732421875000"},
		{"pos64 pi exact 50", func() string {
			return fpos64("3.14159265358979323846", exactPosOptions(50))
		}, "3.14159265358979311599796346854418516159057617187500"},
		{"pos64 pi unique", func() string {
			return fpos64("3.14159265358979323846", defaultPosOptions())
		}, "3.141592653589793"},

		{"pos32 smallest exact 149", func() string {
			return fpos32(math.Float32frombits(1), posOptions(false, true, 149, -1, TrimModeNone, false, -1, -1))
		}, "0.00000000000000000000000000000000000000000000140129846432" +
			"4817070923729583289916131280261941876515771757068283889791" +
			"08268586060148663818836212158203125"},
		{"pos64 smallest exact 1074", func() string {
			return fpos64(math.Float64frombits(1), posOptions(false, true, 1074, -1, TrimModeNone, false, -1, -1))
		}, "0.00000000000000000000000000000000000000000000000000000000" +
			"0000000000000000000000000000000000000000000000000000000000" +
			"0000000000000000000000000000000000000000000000000000000000" +
			"0000000000000000000000000000000000000000000000000000000000" +
			"0000000000000000000000000000000000000000000000000000000000" +
			"0000000000000000000000000000000000049406564584124654417656" +
			"8792868221372365059802614324764425585682500675507270208751" +
			"8652998363616359923797965646954457177309266567103559397963" +
			"9877479601078187812630071319031140452784581716784898210368" +
			"8718636056998730723050006387409153564984387312473397273169" +
			"6151400317153853980741262385655911710266585566867681870395" +
			"6031062493194527159149245532930545654440112748012970999954" +
			"1931989409080416563324524757147869014726780159355238611550" +
			"1348035264934720193790268107107491703332226844753335720832" +
			"4319360923828934583680601060115061698097530783422773183292" +
			"4790498252473077637592724787465608477820373446969953364701" +
			"7972677717585125660551199131504891101451037862738167250955" +
			"8373897335989936648099411642057026370902792427675445652290" +
			"87538682506419718265533447265625"},

		{"pos32 largest exact 0", func() string { return fpos32(f32x, exactPosOptions(0)) },
			"340282346638528859811704183484516925440."},
		{"pos64 largest exact 0", func() string { return fpos64(f64x, exactPosOptions(0)) },
			"1797693134862315708145274237317043567980705675258449965989" +
				"1747680315726078002853876058955863276687817154045895351438" +
				"2464234321326889464182768467546703537516986049910576551282" +
				"0762454900903893289440758685084551339423045832369032229481" +
				"6580855933212334827479782620414472316873817718091929988125" +
				"0404026184124858368."},
		{"pos32 largest unique", func() string { return fpos32(f32x, defaultPosOptions()) },
			"340282350000000000000000000000000000000."},

		{"pos32 largest unique fractional precision 0", func() string {
			return fpos32(f32x, posOptions(true, true, 0, -1, TrimModeNone, false, -1, -1))
		}, "340282350000000000000000000000000000000."},
		{"pos32 largest unique fractional precision 4", func() string {
			return fpos32(f32x, posOptions(true, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "340282350000000000000000000000000000000."},
		{"pos32 largest unique fractional min digits 0", func() string {
			return fpos32(f32x, posOptions(true, true, -1, 0, TrimModeNone, false, -1, -1))
		}, "340282346638528859811704183484516925440."},
		{"pos32 largest unique fractional min digits 4", func() string {
			return fpos32(f32x, posOptions(true, true, -1, 4, TrimModeNone, false, -1, -1))
		}, "340282346638528859811704183484516925440.0000"},
		{"pos32 largest unique fractional min/precision 4", func() string {
			return fpos32(f32x, posOptions(true, true, 4, 4, TrimModeNone, false, -1, -1))
		}, "340282346638528859811704183484516925440.0000"},
		{"pos32 largest unique total precision 4", func() string {
			return fpos32(f32x, posOptions(true, false, 4, -1, TrimModeNone, false, -1, -1))
		}, "340300000000000000000000000000000000000."},
		{"pos32 largest unique total precision 20", func() string {
			return fpos32(f32x, posOptions(true, false, 20, -1, TrimModeNone, false, -1, -1))
		}, "340282350000000000000000000000000000000."},
		{"pos32 largest unique total min digits 4", func() string {
			return fpos32(f32x, posOptions(true, false, -1, 4, TrimModeNone, false, -1, -1))
		}, "340282350000000000000000000000000000000."},
		{"pos32 largest unique total min digits 20", func() string {
			return fpos32(f32x, posOptions(true, false, -1, 20, TrimModeNone, false, -1, -1))
		}, "340282346638528859810000000000000000000."},
		{"pos32 largest unique total min digits 15", func() string {
			return fpos32(f32x, posOptions(true, false, -1, 15, TrimModeNone, false, -1, -1))
		}, "340282346638529000000000000000000000000."},
		{"pos32 largest exact total precision 4", func() string {
			return fpos32(f32x, posOptions(false, false, 4, -1, TrimModeNone, false, -1, -1))
		}, "340300000000000000000000000000000000000."},

		{"sci64 gh18609 unique", func() string { return fsci64(a, defaultSciOptions()) },
			"-6.310887241768095e-30"},
		{"sci64 gh18609 exact 15", func() string { return fsci64(a, exactSciOptions(15)) },
			"-6.310887241768094e-30"},
		{"sci64 gh18609 unique precision 15", func() string {
			return fsci64(a, sciOptions(true, 15, -1, TrimModeNone, false, -1, -1))
		}, "-6.310887241768095e-30"},
		{"sci64 gh18609 unique min 15", func() string {
			return fsci64(a, sciOptions(true, -1, 15, TrimModeNone, false, -1, -1))
		}, "-6.310887241768095e-30"},
		{"sci64 gh18609 unique precision/min 15", func() string {
			return fsci64(a, sciOptions(true, 15, 15, TrimModeNone, false, -1, -1))
		}, "-6.310887241768095e-30"},
		{"sci64 gh18609 unique precision 14", func() string {
			return fsci64(a, sciOptions(true, 14, -1, TrimModeNone, false, -1, -1))
		}, "-6.31088724176809e-30"},
		{"sci64 gh18609 unique min 16", func() string {
			return fsci64(a, sciOptions(true, -1, 16, TrimModeNone, false, -1, -1))
		}, "-6.3108872417680944e-30"},
		{"sci64 gh18609 unique precision 16", func() string {
			return fsci64(a, sciOptions(true, 16, -1, TrimModeNone, false, -1, -1))
		}, "-6.310887241768095e-30"},
		{"sci64 gh18609 unique min 14", func() string {
			return fsci64(a, sciOptions(true, -1, 14, TrimModeNone, false, -1, -1))
		}, "-6.310887241768095e-30"},
		{"sci64 1e120 min digits 3", func() string {
			return fsci64("1e120", sciOptions(true, -1, 3, TrimModeNone, false, -1, -1))
		}, "1.000e+120"},
		{"sci64 1e100 min digits 3", func() string {
			return fsci64("1e100", sciOptions(true, -1, 3, TrimModeNone, false, -1, -1))
		}, "1.000e+100"},

		{"pos32 1.0 exact trailing zeros", func() string { return fpos32("1.0", exactPosOptions(3)) }, "1.000"},
		{"pos64 1.0 exact trailing zeros", func() string { return fpos64("1.0", exactPosOptions(3)) }, "1.000"},
		{"sci32 1.0 exact trailing zeros", func() string { return fsci32("1.0", exactSciOptions(3)) }, "1.000e+00"},
		{"sci64 1.0 exact trailing zeros", func() string { return fsci64("1.0", exactSciOptions(3)) }, "1.000e+00"},
		{"pos32 1.5 exact trailing zeros", func() string { return fpos32("1.5", exactPosOptions(3)) }, "1.500"},
		{"pos64 1.5 exact trailing zeros", func() string { return fpos64("1.5", exactPosOptions(3)) }, "1.500"},
		{"sci32 1.5 exact trailing zeros", func() string { return fsci32("1.5", exactSciOptions(3)) }, "1.500e+00"},
		{"sci64 1.5 exact trailing zeros", func() string { return fsci64("1.5", exactSciOptions(3)) }, "1.500e+00"},
		{"pos64 324 exact total precision 5", func() string {
			return fpos64("324", posOptions(false, false, 5, -1, TrimModeNone, false, -1, -1))
		}, "324.00"},
	}
	checkFormatCases(t, cases)
}

type scalarKind int

const (
	kindHalf scalarKind = iota
	kindFloat32
	kindFloat64
)

func mustHalfBitsDecimal(s string) uint16 {
	bits, ok := halfBitsFromDecimal(s)
	if !ok {
		panic("bad half decimal " + s)
	}
	return bits
}

func positionalByKind(kind scalarKind, decimal string, opt *Options) string {
	switch kind {
	case kindHalf:
		return PositionalHalf(mustHalfBitsDecimal(decimal), opt)
	case kindFloat32:
		return PositionalFloat32(mustParseFloat32(decimal), opt)
	case kindFloat64:
		return PositionalFloat64(mustParseFloat64(decimal), opt)
	default:
		panic("bad kind")
	}
}

func scientificByKind(kind scalarKind, decimal string, opt *Options) string {
	switch kind {
	case kindHalf:
		return ScientificHalf(mustHalfBitsDecimal(decimal), opt)
	case kindFloat32:
		return ScientificFloat32(mustParseFloat32(decimal), opt)
	case kindFloat64:
		return ScientificFloat64(mustParseFloat64(decimal), opt)
	default:
		panic("bad kind")
	}
}

func positionalOverflowsByKind(kind scalarKind, decimal string, opt *Options) bool {
	switch kind {
	case kindHalf:
		_, ok := formatHalfPositional(mustHalfBitsDecimal(decimal), opt)
		return !ok
	case kindFloat32:
		_, ok := formatFloat32Positional(mustParseFloat32(decimal), opt)
		return !ok
	case kindFloat64:
		_, ok := formatFloat64Positional(mustParseFloat64(decimal), opt)
		return !ok
	default:
		panic("bad kind")
	}
}

func scalarKindName(kind scalarKind) string {
	switch kind {
	case kindHalf:
		return "float16"
	case kindFloat32:
		return "float32"
	case kindFloat64:
		return "float64"
	default:
		panic("bad kind")
	}
}

// TestDragon4PositionalInterface translates the float16/float32/float64 parts
// of TestRealScalars.test_dragon4_positional_interface.
func TestDragon4PositionalInterface(t *testing.T) {
	for _, kind := range []scalarKind{kindHalf, kindFloat32, kindFloat64} {
		t.Run(scalarKindName(kind), func(t *testing.T) {
			cases := []struct {
				name string
				in   string
				opt  *Options
				want string
			}{
				{"padding positive", "1.0", posOptions(true, true, -1, -1, TrimModeNone, false, 4, 4), "   1.    "},
				{"padding negative", "-1.0", posOptions(true, true, -1, -1, TrimModeNone, false, 4, 4), "  -1.    "},
				{"padding negative fraction", "-10.2", posOptions(true, true, -1, -1, TrimModeNone, false, 4, 4), " -10.2   "},
				{"fixed mode", "1.0", posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1), "1.0000"},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if got := positionalByKind(kind, tc.in, tc.opt); got != tc.want {
						t.Fatalf("got %q, want %q", got, tc.want)
					}
				})
			}
		})
	}
}

// TestDragon4PositionalInterfaceTrim translates the float16/float32/float64
// parts of TestRealScalars.test_dragon4_positional_interface_trim.
func TestDragon4PositionalInterfaceTrim(t *testing.T) {
	for _, kind := range []scalarKind{kindHalf, kindFloat32, kindFloat64} {
		t.Run(scalarKindName(kind), func(t *testing.T) {
			want12 := "1.2"
			if kind == kindHalf {
				want12 = "1.2002"
			}
			cases := []struct {
				name string
				in   string
				opt  *Options
				want string
			}{
				{"keep", "1.", posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1), "1.0000"},
				{"trim zeros one", "1.", posOptions(false, true, 4, -1, TrimModeZeros, false, -1, -1), "1."},
				{"trim zeros 1.2", "1.2", posOptions(false, true, 4, -1, TrimModeZeros, false, -1, -1), want12},
				{"leave one zero one", "1.", posOptions(false, true, 4, -1, TrimModeLeaveOneZero, false, -1, -1), "1.0"},
				{"leave one zero 1.2", "1.2", posOptions(false, true, 4, -1, TrimModeLeaveOneZero, false, -1, -1), want12},
				{"leave one zero unique", "1.", posOptions(true, true, -1, -1, TrimModeLeaveOneZero, false, -1, -1), "1.0"},
				{"drop point one", "1.", posOptions(false, true, 4, -1, TrimModeDptZeros, false, -1, -1), "1"},
				{"drop point 1.2", "1.2", posOptions(false, true, 4, -1, TrimModeDptZeros, false, -1, -1), want12},
				{"drop point unique", "1.", posOptions(true, true, -1, -1, TrimModeDptZeros, false, -1, -1), "1"},
				{"drop point rounded", "1.001", posOptions(true, true, 1, -1, TrimModeDptZeros, false, -1, -1), "1"},
				{"drop point right padding zero", "1.0", posOptions(true, true, -1, -1, TrimModeDptZeros, false, -1, 0), "1 "},
				{"drop point right padding two", "1.0", posOptions(true, true, -1, -1, TrimModeDptZeros, false, -1, 2), "1   "},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if got := positionalByKind(kind, tc.in, tc.opt); got != tc.want {
						t.Fatalf("got %q, want %q", got, tc.want)
					}
				})
			}
		})
	}
}

// TestDragon4PositionalInterfaceOverflow translates the overflow checks in
// TestRealScalars.test_dragon4_positional_interface_overflow. NumPy raises
// RuntimeError through its Python layer; the error-returning internal Go
// translation reports failure and the public string API returns empty.
func TestDragon4PositionalInterfaceOverflow(t *testing.T) {
	for _, kind := range []scalarKind{kindHalf, kindFloat32, kindFloat64} {
		for _, padVal := range []int32{100000, math.MaxInt32} {
			t.Run(scalarKindName(kind)+"/"+strconv.Itoa(int(padVal)), func(t *testing.T) {
				cases := []struct {
					name string
					opt  *Options
				}{
					{"precision", posOptions(false, true, padVal, -1, TrimModeNone, false, -1, -1)},
					{"pad left", posOptions(true, true, 2, -1, TrimModeNone, false, padVal, -1)},
					{"pad right", posOptions(true, true, 2, -1, TrimModeNone, false, -1, padVal)},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						if !positionalOverflowsByKind(kind, "1.047", tc.opt) {
							t.Fatal("internal formatter did not report the too-large result")
						}
						if got := positionalByKind(kind, "1.047", tc.opt); got != "" {
							t.Fatalf("public formatter returned %q, want empty failure marker", got)
						}
					})
				}
			})
		}
	}
}

// TestDragon4ScientificInterface translates the float16/float32/float64 parts
// of TestRealScalars.test_dragon4_scientific_interface.
func TestDragon4ScientificInterface(t *testing.T) {
	for _, kind := range []scalarKind{kindHalf, kindFloat32, kindFloat64} {
		t.Run(scalarKindName(kind), func(t *testing.T) {
			cases := []struct {
				name string
				in   string
				opt  *Options
				want string
			}{
				{"exp digits", "1.23e1", sciOptions(true, -1, -1, TrimModeNone, false, -1, 5), "1.23e+00001"},
				{"fixed mode", "1.0", sciOptions(false, 4, -1, TrimModeNone, false, -1, -1), "1.0000e+00"},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if got := scientificByKind(kind, tc.in, tc.opt); got != tc.want {
						t.Fatalf("got %q, want %q", got, tc.want)
					}
				})
			}
		})
	}
}

// TestScientificTrimAndSign covers scientific-mode trim and sign behavior that
// is documented in arrayprint.py and directly implied by dragon4.c's control
// flow. In particular, TrimModeDptZeros does not remove a decimal point when
// that point was followed only by digits introduced through rounding; this is
// a quirk of NumPy's FormatScientific pointer arithmetic and is intentionally
// preserved.
func TestScientificTrimAndSign(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"exact one keep", func() string {
			return ScientificFloat64(1, sciOptions(false, 4, -1, TrimModeNone, false, -1, -1))
		}, "1.0000e+00"},
		{"exact one trim zeros", func() string {
			return ScientificFloat64(1, sciOptions(false, 4, -1, TrimModeZeros, false, -1, -1))
		}, "1.e+00"},
		{"exact one leave one zero", func() string {
			return ScientificFloat64(1, sciOptions(false, 4, -1, TrimModeLeaveOneZero, false, -1, -1))
		}, "1.0e+00"},
		{"exact one drop point", func() string {
			return ScientificFloat64(1, sciOptions(false, 4, -1, TrimModeDptZeros, false, -1, -1))
		}, "1e+00"},
		{"rounded zeros drop point quirk", func() string {
			return ScientificFloat64(1.001, sciOptions(false, 1, -1, TrimModeDptZeros, false, -1, -1))
		}, "1.e+00"},
		{"rounded zeros leave point", func() string {
			return ScientificFloat64(1.001, sciOptions(false, 1, -1, TrimModeZeros, false, -1, -1))
		}, "1.e+00"},
		{"positive sign", func() string {
			return ScientificFloat64(12.3, sciOptions(true, -1, -1, TrimModeNone, true, -1, -1))
		}, "+1.23e+01"},
		{"positive sign left padding", func() string {
			return ScientificFloat64(12.3, sciOptions(true, -1, -1, TrimModeNone, true, 5, -1))
		}, "   +1.23e+01"},
		{"negative left padding", func() string {
			return ScientificFloat64(-12.3, sciOptions(true, -1, -1, TrimModeNone, false, 6, -1))
		}, "    -1.23e+01"},
		{"zero exponent digits", func() string {
			return ScientificFloat64(1.23, sciOptions(true, -1, -1, TrimModeNone, false, -1, 0))
		}, "1.23e+"},
		{"one exponent digit", func() string {
			return ScientificFloat64(1.23, sciOptions(true, -1, -1, TrimModeNone, false, -1, 1))
		}, "1.23e+0"},
		{"exponent digits above five clamp", func() string {
			return ScientificFloat64(1.23, sciOptions(true, -1, -1, TrimModeNone, false, -1, 6))
		}, "1.23e+00000"},
	}
	checkFormatCases(t, cases)
}

func TestInfAndNanSignBehavior(t *testing.T) {
	opt := posOptions(true, true, -1, -1, TrimModeNone, true, -1, -1)
	if got := PositionalFloat64(math.Inf(1), opt); got != "+inf" {
		t.Errorf("+inf positional: got %q", got)
	}
	if got := ScientificFloat64(math.Inf(1), sciOptions(true, -1, -1, TrimModeNone, true, -1, -1)); got != "+inf" {
		t.Errorf("+inf scientific: got %q", got)
	}
	if got := PositionalFloat64(math.Inf(-1), opt); got != "-inf" {
		t.Errorf("-inf positional: got %q", got)
	}
	if got := PositionalFloat64(math.NaN(), opt); got != "nan" {
		t.Errorf("nan positional: got %q", got)
	}
	if got := ScientificFloat64(math.NaN(), sciOptions(true, -1, -1, TrimModeNone, true, -1, -1)); got != "nan" {
		t.Errorf("nan scientific: got %q", got)
	}
}

// TestRoundingCarry covers the post-processing loop in dragon4Core that
// propagates a carry through leading nines and increments the decimal exponent.
func TestRoundingCarry(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"scientific 9.99 precision zero", func() string {
			return ScientificFloat64(9.99, exactSciOptions(0))
		}, "1.e+01"},
		{"scientific 9.99 precision one", func() string {
			return ScientificFloat64(9.99, exactSciOptions(1))
		}, "1.0e+01"},
		{"scientific 0.999 precision zero", func() string {
			return ScientificFloat64(0.999, exactSciOptions(0))
		}, "1.e+00"},
		{"positional 9.99 precision zero", func() string {
			return PositionalFloat64(9.99, exactPosOptions(0))
		}, "10."},
		{"positional 0.999 precision zero", func() string {
			return PositionalFloat64(0.999, exactPosOptions(0))
		}, "1."},
	}
	checkFormatCases(t, cases)
}

// TestScientificBufferTruncation checks deterministic truncation at the end of
// the fixed 16384-byte representation buffer. The first case fits completely;
// the second has room only for a partial exponent; the third is entirely
// padding because the digit and NUL share the final in-buffer position in C's
// pointer arithmetic.
func TestScientificBufferTruncation(t *testing.T) {
	makeOpt := func(padLeft int32) *Options {
		return sciOptions(true, 2, -1, TrimModeNone, false, padLeft, 5)
	}

	full := ScientificHalf(0x3c00, makeOpt(16000))
	if len(full) != 16008 || !strings.HasSuffix(full, "1.e+00000") {
		t.Errorf("untruncated padded output: length %d, suffix %q", len(full), full[max(0, len(full)-12):])
	}

	partial := ScientificHalf(0x3c00, makeOpt(16380))
	if len(partial) != 16383 || !strings.HasSuffix(partial, "1.e+") {
		t.Errorf("partially truncated padded output: length %d, suffix %q", len(partial), partial[max(0, len(partial)-12):])
	}

	filled := ScientificHalf(0x3c00, makeOpt(16384))
	if len(filled) != 16383 || strings.Trim(filled, " ") != "" {
		t.Errorf("padding-filled output: length %d, non-space content %q", len(filled), strings.Trim(filled, " "))
	}
}
