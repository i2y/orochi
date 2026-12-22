// Package zstd is a Go translation of the zstd library 1.6.0 (lib/common,
// lib/compress, lib/decompress and lib/dictBuilder). Each file names the C
// files that it translates.
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.
//
// # Names
//
// The names are those of the C library. The prefixes ZSTD_ and ZDICT_ are
// dropped: a function or type of zstd.h or zdict.h starts with an upper-case
// letter (ZSTD_createDCtx is CreateDCtx, ZSTD_DCtx_setParameter is the method
// DCtx.SetParameter), an internal one with a lower-case letter
// (ZSTD_highbit32 is highbit32). The prefixes FSE_, HUF_, BIT_ and XXH_ stay,
// and so does the spelling of constants: ZSTD_BLOCKSIZE_MAX is BLOCKSIZE_MAX,
// ZSTD_c_windowLog is C_windowLog, ZSTD_error_srcSize_wrong is
// Error_srcSize_wrong.
//
// # Values
//
// A C function that returns a size_t which is a size or an error code returns
// two values here: the size and an ErrorCode, 0 when there is no error.
// Exported functions return the error as an error, which is an ErrorCode when
// it is not nil.
//
// Pointers became slices and indices. A pointer and a size are one slice. Go
// panics where C would read or write outside a buffer, so each check of the C
// code that keeps a pointer inside its buffer is here too, and comments that
// start with "orochi:" say where the Go code needs another one.
//
// # Left out
//
// These parts of the library have no counterpart here, because the _zstd
// module of CPython cannot reach them:
//
//   - the assembly file huf_decompress_amd64.S, the SIMD variants of the match
//     finders and the DYNAMIC_BMI2 variants, which give the same results as
//     the scalar code that is translated;
//   - the legacy formats before zstd 0.8 (lib/legacy), which the library
//     decompresses only when it is built with ZSTD_LEGACY_SUPPORT, and the
//     deprecated functions (lib/deprecated);
//   - the trainers of dictionaries that ZDICT_trainFromBuffer does not use: the
//     COVER one, the fast COVER one with given parameters and the legacy one,
//     with its suffix sort (lib/dictBuilder/divsufsort.c);
//   - the external sequence producer and the functions that take or give
//     sequences; their parameters are checked and kept, as in C;
//   - the pool of threads that contexts can share (ZSTD_createThreadPool);
//   - tracing (zstd_trace.h), static allocation (ZSTD_initStatic*) and custom
//     allocators (ZSTD_customMem).
package zstd
