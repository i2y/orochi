package aotprofile

import (
	"fmt"
	"strings"
)

// Type is a type of a profile, read by ParseType.
type Type struct {
	// Name is the name of a builtin type, or of a class of another module
	// (decimal.Decimal). It is the qualified name for a class of the program,
	// whose file is Path. It is "" for a union.
	Path, Name string
	// Args are the types in the brackets, in their order. Any says that a
	// tuple has any number of items of the one type in Args.
	Args []Type
	Any  bool
	// Alts are the types of a union, two or more.
	Alts []Type
}

// String returns t as it stands in a profile.
func (t Type) String() string {
	if len(t.Alts) > 0 {
		parts := make([]string, len(t.Alts))
		for i, a := range t.Alts {
			parts[i] = a.String()
		}
		return strings.Join(parts, " | ")
	}
	s := PlainName(t.Name)
	if t.Path != "" {
		s = ClassName(t.Path, t.Name)
	}
	if len(t.Args) == 0 {
		return s
	}
	parts := make([]string, len(t.Args), len(t.Args)+1)
	for i, a := range t.Args {
		parts[i] = a.String()
	}
	if t.Any {
		parts = append(parts, "...")
	}
	return s + "[" + strings.Join(parts, ", ") + "]"
}

// special are the characters that mean something in a type; a path or a name
// that has one is written with it escaped, as % and two hexadecimal digits.
const special = "%[]|,: "

func escape(s string) string {
	if !strings.ContainsAny(s, special) {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(special, s[i]) >= 0 {
			fmt.Fprintf(&b, "%%%02X", s[i])
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func unescape(s string) (string, bool) {
	if !strings.Contains(s, "%") {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		var c byte
		if i+3 > len(s) {
			return "", false
		}
		if n, err := fmt.Sscanf(s[i+1:i+3], "%02X", &c); n != 1 || err != nil {
			return "", false
		}
		b.WriteByte(c)
		i += 2
	}
	return b.String(), true
}

// ClassName returns the name of the class or the function name of the file
// path of the program.
func ClassName(path, name string) string { return escape(path) + ":" + escape(name) }

// PlainName returns the name of a type of no file of the program.
func PlainName(name string) string { return escape(name) }

// maxDepth is how deep the brackets of a type that ParseType reads are
// nested. The recorder writes far fewer.
const maxDepth = 50

// ParseType reads a type.
func ParseType(s string) (Type, error) {
	p := typeParser{rest: s}
	t, ok := p.union(maxDepth)
	if !ok || p.rest != "" {
		return Type{}, fmt.Errorf("%q is not a type of a profile", s)
	}
	return t, nil
}

type typeParser struct{ rest string }

func (p *typeParser) eat(s string) bool {
	rest, ok := strings.CutPrefix(p.rest, s)
	p.rest = rest
	return ok
}

func (p *typeParser) union(depth int) (Type, bool) {
	var alts []Type
	for {
		t, ok := p.one(depth)
		if !ok {
			return Type{}, false
		}
		alts = append(alts, t)
		if !p.eat(" | ") {
			break
		}
	}
	if len(alts) == 1 {
		return alts[0], true
	}
	return Type{Alts: alts}, true
}

func (p *typeParser) one(depth int) (Type, bool) {
	n := strings.IndexAny(p.rest, "[]|, ")
	if n < 0 {
		n = len(p.rest)
	}
	word := p.rest[:n]
	p.rest = p.rest[n:]
	var t Type
	path, name, inFile := strings.Cut(word, ":")
	if !inFile {
		path, name = "", word
	}
	var ok1, ok2 bool
	t.Path, ok1 = unescape(path)
	t.Name, ok2 = unescape(name)
	if !ok1 || !ok2 || t.Name == "" || word == "..." || inFile && (t.Path == "" || strings.Contains(name, ":")) {
		return Type{}, false
	}
	if !p.eat("[") {
		return t, true
	}
	if depth == 0 {
		return Type{}, false
	}
	for {
		if len(t.Args) == 1 && t.Name == "tuple" && p.eat("...") {
			t.Any = true
			return t, p.eat("]")
		}
		arg, ok := p.union(depth - 1)
		if !ok {
			return Type{}, false
		}
		t.Args = append(t.Args, arg)
		if p.eat("]") {
			return t, true
		}
		if !p.eat(", ") {
			return Type{}, false
		}
	}
}
