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

// Package dragon4 is a faithful Go translation of the IEEE binary16,
// binary32, and binary64 parts of NumPy 2.5.5's dragon4.c.
//
// The package implements NumPy's version of Ryan Juckett's Dragon4 float
// formatting algorithm, including its positional and scientific formatters,
// unique and exact digit modes, cutoff modes, trimming, padding, and exponent
// padding. It is intended to reproduce NumPy's strings character for
// character.
//
// NumPy's long-double formats are deliberately not implemented: Intel 80-bit
// extended precision, IEEE binary128, and IBM double-double are out of scope
// for this package. Only half (supplied as its 16-bit IEEE representation),
// float32, and float64 are supported.
//
// The package keeps no mutable global state. Every call uses its own scratch
// memory, unlike the C implementation's thread-local static scratch block,
// so calls are safe for concurrent use.
//
// A nil *Options value selects the defaults of NumPy's public
// format_float_positional or format_float_scientific function: unique digits,
// no precision limit, no minimum digits, no explicit positive sign, TrimModeNone,
// no whitespace padding, and the default exponent width.
//
// The exported formatting functions return strings because that is the form
// needed by interpreters. NumPy's C/Python layer reports "Float formatting
// result too large" when the fixed 16384-byte output buffer is insufficient;
// the exported string-only functions return the empty string in that case.
// Since every successful Dragon4 representation is non-empty, this failure is
// unambiguous. (The positional formatter is the one with this error path; the
// scientific formatter truncates within the fixed buffer instead.)
package dragon4
