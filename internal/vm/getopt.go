// Translates Python/getopt.c and Include/internal/pycore_getopt.h of
// CPython 3.15.3: the parser of the command line's options, modified (by
// Georg Brandl) to support --help and --version.
//
// orochi: the C globals _PyOS_opterr, _PyOS_optind, _PyOS_optarg and
// opt_ptr are the fields of a getoptState, since interpreters may start in
// parallel; the messages go to the run's standard error instead of the C
// library's stderr, and an argument in them is encoded as cfprintf_ls
// (initconfig.go) says. The command line is wide strings in CPython (the
// arguments decoded with Py_DecodeLocale); here it is generalized UTF-8
// (see Py_DecodeLocale in initconfig.go), read one code point at a time.
// The /? option exists on Windows only, as in CPython.

// The notice of Python/getopt.c:
/*---------------------------------------------------------------------------*
 * <RCS keywords>
 *
 * C++ Library
 *
 * Copyright 1992-1994, David Gottner
 *
 *                    All Rights Reserved
 *
 * Permission to use, copy, modify, and distribute this software and its
 * documentation for any purpose and without fee is hereby granted,
 * provided that the above copyright notice, this permission notice and
 * the following disclaimer notice appear unmodified in all copies.
 *
 * I DISCLAIM ALL WARRANTIES WITH REGARD TO THIS SOFTWARE, INCLUDING ALL
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS.  IN NO EVENT SHALL I
 * BE LIABLE FOR ANY SPECIAL, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY
 * DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA, OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT
 * OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 *---------------------------------------------------------------------------*/

package vm

import (
	"io"
	"runtime"
	"strings"

	"github.com/i2y/orochi/internal/gutf8"
)

// _PyOS_LongOption is a long option of the command line.
type _PyOS_LongOption struct {
	Name   string
	HasArg int
	Val    int
}

// getoptState is the state of a parse of the command line: CPython's
// globals of getopt.c.
type getoptState struct {
	opterr int    // generate error messages
	optind int    // index into argv array
	optarg string // optional argument

	// optPtr is the rest of the argument being parsed (CPython's opt_ptr,
	// a pointer into it).
	optPtr string

	// runtime is the run whose locale encodes the messages (cfprintf_ls).
	runtime *_PyRuntimeState

	// stderr is where the messages go (CPython's stderr).
	stderr io.Writer
}

/* Python command line short and long options */

const SHORT_OPTS = "bBc:dEhiIm:OPqRsStuvVW:xX:?"

var longopts = []_PyOS_LongOption{
	/* name, has_arg, val (used in switch in initconfig.c) */
	{"check-hash-based-pycs", 1, 0},
	{"help-all", 0, 1},
	{"help-env", 0, 2},
	{"help-xoptions", 0, 3},
	{"", 0, -1}, /* sentinel */
}

// EOF is the value of _PyOS_GetOpt at the end of the options (C's EOF).
const EOF = -1

// _PyOS_ResetGetOpt starts a new parse that writes its messages to stderr.
// orochi: it returns the state that the C function resets.
func _PyOS_ResetGetOpt(runtime *_PyRuntimeState, stderr io.Writer) *getoptState {
	return &getoptState{
		opterr:  1,
		optind:  1,
		optarg:  "",
		optPtr:  "",
		runtime: runtime,
		stderr:  stderr,
	}
}

// _PyOS_GetOpt returns the next option of argv: its character, the val of
// a long option (storing its index in *longindex), '_' for an error (with
// a message when opterr is set), or EOF after the last option. The
// argument of an option that takes one is in optarg.
func (g *getoptState) _PyOS_GetOpt(argv []string, longindex *int) int {
	argc := len(argv)
	var option rune

	if g.optPtr == "" {

		if g.optind >= argc {
			return -1
		} else if runtime.GOOS == "windows" && argv[g.optind] == "/?" {
			g.optind++
			return 'h'
		} else if !strings.HasPrefix(argv[g.optind], "-") ||
			argv[g.optind] == "-" /* lone dash */ {
			return -1
		} else if argv[g.optind] == "--" {
			g.optind++
			return -1
		} else if argv[g.optind] == "--help" {
			g.optind++
			return 'h'
		} else if argv[g.optind] == "--version" {
			g.optind++
			return 'V'
		}

		g.optPtr = argv[g.optind][1:]
		g.optind++
	}

	if g.optPtr == "" {
		return -1
	}
	option, size := gutf8.DecodeRuneInString(g.optPtr)
	g.optPtr = g.optPtr[size:]

	if option == '-' {
		// Parse long option.
		if g.optPtr == "" {
			if g.opterr != 0 {
				cfputs("Expected long option\n", g.stderr)
			}
			return -1
		}
		*longindex = 0
		var opt *_PyOS_LongOption
		for opt = &longopts[*longindex]; opt.Name != ""; {
			if opt.Name == g.optPtr {
				break
			}
			*longindex++
			opt = &longopts[*longindex]
		}
		if opt.Name == "" {
			if g.opterr != 0 {
				cfprintf_ls(g.runtime, g.stderr, "Unknown option: %ls\n", argv[g.optind-1])
			}
			return '_'
		}
		g.optPtr = ""
		if opt.HasArg == 0 {
			return opt.Val
		}
		if g.optind >= argc {
			if g.opterr != 0 {
				cfprintf_ls(g.runtime, g.stderr, "Argument expected for the %ls options\n",
					argv[g.optind-1])
			}
			return '_'
		}
		g.optarg = argv[g.optind]
		g.optind++
		return opt.Val
	}

	ptr := strings.IndexRune(SHORT_OPTS, option)
	if ptr < 0 {
		if g.opterr != 0 {
			// orochi: (char)option, the low byte of the character, as
			// CPython prints it.
			cfputs("Unknown option: -"+string([]byte{byte(option)})+"\n", g.stderr)
		}
		return '_'
	}

	if ptr+1 < len(SHORT_OPTS) && SHORT_OPTS[ptr+1] == ':' {
		if g.optPtr != "" {
			g.optarg = g.optPtr
			g.optPtr = ""
		} else {
			if g.optind >= argc {
				if g.opterr != 0 {
					cfputs("Argument expected for the -"+string([]byte{byte(option)})+" option\n", g.stderr)
				}
				return '_'
			}

			g.optarg = argv[g.optind]
			g.optind++
		}
	}

	return int(option)
}
