// Package coremath is a translation to Go of the functions of CORE-MATH
// (https://core-math.gitlabpages.inria.fr/), which round correctly: each returns
// the floating-point number nearest to the exact value of the function, as IEEE
// 754 recommends. Their results are therefore the same on every platform.
// internal/vm's libm.go, the C library of the math, cmath and float code, calls
// them, and so does internal/numpy. The C sources are those of commit
// df4d068f2408344133a0963b08b80ef6b0752fd2, which tools/fetch-core-math.sh
// fetches into third_party/core-math-src.
//
// Each Go file translates one C file of src/binary64 or src/binary32, which it
// names, and keeps its order, its comments and the names of its functions and
// tables. The names of a file's static functions and tables take the prefix of
// the function that the file is for (exp_muldd for muldd in exp.c), as one Go
// package holds every file. The rules of the translation:
//
//   - Products are rounded. CORE-MATH is correct with the contraction of
//     multiplications and additions into fused multiply-adds everywhere or
//     nowhere (its README). Go fuses x*y + z on some architectures, even across
//     statements and through the variables and results of inlined functions,
//     so every floating-point product is written float64(x*y), or float32(x*y),
//     which stops the fusion: the code computes as the C compiled with
//     -ffp-contract=off. A product may stay as it is only as an argument of
//     math.FMA, an operand of a multiplication, a division or a comparison, or
//     the argument of a conversion; TestProductsRound checks this. The C's
//     __builtin_fma is math.FMA.
//   - Expressions are evaluated at run time. CORE-MATH's code assumes that
//     every operation is rounded when it runs (it is compiled with
//     -frounding-math, or #pragma STDC FENV_ACCESS ON). Go evaluates an
//     expression of constants exactly, at compile time, so the translation
//     writes the rounded value of such an expression, and an operation that is
//     there to raise a flag, such as the multiplication of a volatile double by
//     itself, takes its operand through volatile64 or volatile32.
//   - Rounding is to nearest. Go has no other rounding mode, so the code that
//     the C runs in the other modes, if it asks fegetround, is dropped.
//   - The flags of IEEE 754 are raised as the C raises them: overflow,
//     underflow, invalid and divide-by-zero, by the same operations, which run
//     on the same hardware. NumPy reads them to warn. feraiseexcept is a
//     multiplication that raises the flag (raiseUnderflow). errno is not set
//     (CORE-MATH sets it only with CORE_MATH_SUPPORT_ERRNO, which is off by
//     default), and inexact is not checked (CORE_MATH_CHECK_INEXACT is off).
//   - The C's functions of fenv.h (fetestexcept, feclearexcept, fegetexceptflag,
//     fesetexceptflag, feholdexcept and feupdateenv, and the FE_* flags) are
//     those of fenv.go, the only file that reads or writes the flags of
//     internal/numpy/fpstatus; the translation calls them as the C's portable
//     branch does, with fenvPass where an operation must stay on one side of the
//     call (fenv.go says when). feraiseexcept is not among them: it stays an
//     operation that raises the flag, as above.
//   - The code for x86 only (intrinsics and asm) is translated as the C's
//     portable branch, which computes the same values.
package coremath
