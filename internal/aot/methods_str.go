package aot

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// This file has the methods of str (methods.go has how they are called). The
// object is an exact str, and so are the arguments that have to be strs: the
// functions of aotrt take their characters. A call that the interpreter's
// method raises for (an empty separator, a character that cannot be encoded)
// stops before it.

func init() {
	methodOwners[KindStr] = "str"
	maps.Copy(methodKeywords, map[string][]string{
		"str.split":      {"sep", "maxsplit"},
		"str.rsplit":     {"sep", "maxsplit"},
		"str.splitlines": {"keepends"},
		"str.replace":    {"", "", "count"},
		"str.expandtabs": {"tabsize"},
		"str.encode":     {"encoding", "errors"},
	})
	maps.Copy(methods, map[string]*method{
		"str.isalpha":      strTest("IsAlpha"),
		"str.isalnum":      strTest("IsAlnum"),
		"str.isdigit":      strTest("IsDigit"),
		"str.isdecimal":    strTest("IsDecimal"),
		"str.isnumeric":    strTest("IsNumeric"),
		"str.isspace":      strTest("IsSpace"),
		"str.isupper":      strTest("IsUpper"),
		"str.islower":      strTest("IsLower"),
		"str.istitle":      strTest("IsTitle"),
		"str.isprintable":  strTest("IsPrintable"),
		"str.isidentifier": strTest("IsIdentifier"),
		"str.isascii":      strTest("IsASCII"),

		"str.upper":      strOf("StrUpper"),
		"str.lower":      strOf("StrLower"),
		"str.title":      strOf("StrTitle"),
		"str.capitalize": strOf("StrCapitalize"),
		"str.casefold":   strOf("StrCaseFold"),
		"str.swapcase":   strOf("StrSwapCase"),

		"str.strip":        strStrip("StrStrip(%s, %s)"),
		"str.lstrip":       strStrip("StrStripLeft(%s, %s)"),
		"str.rstrip":       strStrip("StrStripRight(%s, %s)"),
		"str.removeprefix": strCut("StrRemovePrefix"),
		"str.removesuffix": strCut("StrRemoveSuffix"),

		"str.find":       searches(KindStr, "StrFind", TypeInt),
		"str.rfind":      searches(KindStr, "StrFindLast", TypeInt),
		"str.index":      searches(KindStr, "StrFind", TypeInt, StopStr),
		"str.rindex":     searches(KindStr, "StrFindLast", TypeInt, StopStr),
		"str.count":      searches(KindStr, "StrCount", TypeInt),
		"str.startswith": searches(KindStr, "StrStarts", TypeBool),
		"str.endswith":   searches(KindStr, "StrEnds", TypeBool),

		"str.split":      strSplit("StrSplit"),
		"str.rsplit":     strSplit("StrSplitRight"),
		"str.partition":  strParts("StrPartition"),
		"str.rpartition": strParts("StrPartitionRight"),
		"str.splitlines": strLines("StrSplitLines"),
		"str.encode":     encodes(TypeBytes, "StrEncode"),
		"str.format": {
			func(st *state, c *methodCall) (opInfo, bool) {
				for _, t := range c.args {
					if !hasText(t.Kind) {
						return opInfo{}, false
					}
				}
				return c.returns(TypeStr, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.StrFormat(ts, %s%s)", self, fg.boxes(pc, c.first, int32(len(c.args))))
			},
		},
		"str.join": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 1 {
					return opInfo{}, false
				}
				switch c.args[0].Kind {
				case KindList, KindTuple, KindDict, KindSet, KindStr:
					return c.returns(TypeStr, StopStr)
				}
				return opInfo{}, false
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.StrJoin(ts, %s, %s)", self, c.data(fg, pc, 0))
			},
		},
		"str.replace": strReplace("StrReplace"),
		"str.translate": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.kinds(KindDict) {
					return opInfo{}, false
				}
				return c.returns(TypeStr, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.StrTranslate(ts, %s, %s)", self, c.data(fg, pc, 0))
			},
		},
		"str.ljust":  strPad("StrLeft"),
		"str.rjust":  strPad("StrRight"),
		"str.center": strPad("StrCenter"),
		"str.zfill": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.has(1, KindInt) {
					return opInfo{}, false
				}
				return c.returns(TypeStr, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.StrZeroFill(ts, %s, %s)", self, c.intOr(fg, pc, 0, ""))
			},
		},
		"str.expandtabs": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.has(0, KindInt) {
					return opInfo{}, false
				}
				return c.returns(TypeStr, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.StrExpandTabs(ts, %s, %s)", self, c.intOr(fg, pc, 0, "8"))
			},
		},
	})
}

// has reports whether the arguments are of the kinds ks, of which those from
// the one at least on can be left out. A bool is an int here.
func (c *methodCall) has(least int, ks ...Kind) bool {
	if len(c.args) < least || len(c.args) > len(ks) {
		return false
	}
	for i, t := range c.args {
		if t.Kind != ks[i] && !(ks[i] == KindInt && t.Kind == KindBool) {
			return false
		}
	}
	return true
}

// intOr returns the int argument i, or other when it is left out.
func (c *methodCall) intOr(fg *funcGen, pc, i int, other string) string {
	if i >= len(c.args) {
		return other
	}
	return fg.intOf(pc, int(c.first)+i)
}

// text is the type of what the method cuts out of its str or bytes.
func (c *methodCall) text() Type { return Type{Kind: c.self.Kind} }

// returnsParts is returns for a new list of parts of the str or bytes.
func (c *methodCall) returnsParts(st *state) (opInfo, bool) {
	t, learns := st.made(KindList, Type{}, c.text())
	info, ok := c.returns(t, StopStr)
	info.Learns = learns
	return info, ok
}

// strTest is a method without arguments that tests the characters.
func strTest(name string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			return c.returns(TypeBool)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fmt.Sprintf("aotrt.StrTest(ts, %s, aotrt.%s)", self, name)
		},
	}
}

// The next ones make the methods that a str and bytes both have: the functions
// of aotrt take arguments of the type of the object, and what they cut out of
// it is of that type.

// strOf is a method without arguments that returns a str or bytes.
func strOf(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			return c.returns(c.text(), StopStr)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s)", function, self)
		},
	}
}

// strStrip has the call of a function, with %s for the object and the
// characters or None.
func strStrip(call string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 && !c.kinds(c.self.Kind) && !c.kinds(KindNone) {
				return opInfo{}, false
			}
			return c.returns(c.text())
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			chars := "aotrt.None()"
			if len(c.args) == 1 {
				chars = c.box(fg, pc, 0)
			}
			return fmt.Sprintf("aotrt."+call, self, chars)
		},
	}
}

func strCut(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.kinds(c.self.Kind) {
				return opInfo{}, false
			}
			return c.returns(c.text())
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fmt.Sprintf("aotrt.%s(ts, %s, %s)", function, self, c.data(fg, pc, 0))
		},
	}
}

// searches is a method of a str, or with KindBytes of a bytes or a bytearray,
// that looks for another one between two bounds, which can be left out: the
// function of aotrt returns a value of the type result. With a stop, -1 is
// where the interpreter raises.
func searches(self Kind, function string, result Type, stops ...StopKind) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) < 1 || len(c.args) > 3 {
				return opInfo{}, false
			}
			for _, t := range c.args[1:] {
				if !isIndex(t.Kind) && t.Kind != KindNone {
					return opInfo{}, false
				}
			}
			switch k := c.args[0].Kind; {
			case self == KindStr && k == KindTuple && result.Kind == KindBool:
				// Any of the strs; the interpreter raises for an item that is
				// none.
				return c.returns(result, StopStr)
			case k != self && !(isBytes(self) && isBytes(k)):
				return opInfo{}, false
			}
			return c.returns(result, stops...)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			bounds := [2]string{"0", "9223372036854775807"}
			for i := range bounds {
				if i+1 < len(c.args) && c.args[i+1].Kind != KindNone {
					bounds[i] = c.intOr(fg, pc, i+1, "")
				}
			}
			sub := c.data(fg, pc, 0)
			if c.args[0].Kind == KindTuple {
				any := fg.temp("bool")
				fg.line("%s, %s = aotrt.%sAny(ts, %s, %s, %s, %s)", any, fg.scratch("ok"), function, self, sub, bounds[0], bounds[1])
				fg.stopIf(StopStr, "!ok", pc)
				return any
			}
			call := fmt.Sprintf("aotrt.%s(%s, %s, %s, %s)", function, self, sub, bounds[0], bounds[1])
			if len(stops) == 0 {
				return call
			}
			i := fg.temp("int64")
			fg.line("%s = %s", i, call)
			fg.stopIf(StopStr, i+" < 0", pc)
			return i
		},
	}
}

func strSplit(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.has(0, c.self.Kind, KindInt) && !c.has(0, KindNone, KindInt) {
				return opInfo{}, false
			}
			return c.returnsParts(st)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			sep := "aotrt.None()"
			if len(c.args) > 0 {
				sep = c.box(fg, pc, 0)
			}
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, %s, %s)", function, self, sep, c.intOr(fg, pc, 1, "-1"))
		},
	}
}

func strLines(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.has(0, KindInt) {
				return opInfo{}, false
			}
			return c.returnsParts(st)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			ends := "false"
			if len(c.args) == 1 {
				ends = fg.truth(pc, int(c.first))
			}
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, %s)", function, self, ends)
		},
	}
}

func strReplace(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.has(2, c.self.Kind, c.self.Kind, KindInt) {
				return opInfo{}, false
			}
			return c.returns(c.text(), StopStr)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, %s, %s, %s)", function, self, c.data(fg, pc, 0), c.data(fg, pc, 1), c.intOr(fg, pc, 2, "-1"))
		},
	}
}

func strParts(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.kinds(c.self.Kind) {
				return opInfo{}, false
			}
			return c.returns(TupleOfItems(c.text(), c.text(), c.text()), StopStr)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, %s)", function, self, c.data(fg, pc, 0))
		},
	}
}

func strPad(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.has(1, KindInt, KindStr) {
				return opInfo{}, false
			}
			return c.returns(TypeStr, StopStr)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			fill := "aotrt.Space()"
			if len(c.args) == 2 {
				fill = c.data(fg, pc, 1)
			}
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, %s, %s)", function, self, c.intOr(fg, pc, 0, ""), fill)
		},
	}
}

// encodings are the encodings that aotrt knows, by the names that a program
// gives them, in lower case and with - for _.
var encodings = map[string]string{
	"utf-8": "UTF8", "utf8": "UTF8", "ascii": "ASCII", "us-ascii": "ASCII", "latin-1": "Latin1", "latin1": "Latin1", "iso-8859-1": "Latin1", "iso8859-1": "Latin1",
}

// errorNames are what str.encode and bytes.decode can take as errors here. They
// are the same without an error, and with one the interpreter makes the call.
var errorNames = []string{"strict", "ignore", "replace", "backslashreplace", "surrogateescape"}

// encodes is str.encode or bytes.decode with constant arguments.
func encodes(result Type, function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			name, errors, ok, known := "utf-8", "strict", true, true
			if len(c.args) > 0 {
				name, ok = st.strConstant(c.first)
			}
			if len(c.args) > 1 {
				errors, known = st.strConstant(c.first + 1)
			}
			c.extra = encodings[strings.ReplaceAll(strings.ToLower(name), "_", "-")]
			if !ok || !known || c.extra == "" || len(c.args) > 2 || !slices.Contains(errorNames, errors) {
				return opInfo{}, false
			}
			return c.returns(result, StopStr)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fg.get(StopStr, pc, "aotrt.%s(ts, %s, aotrt.%s)", function, self, c.extra)
		},
	}
}
