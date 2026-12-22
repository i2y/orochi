// The Debug format of the validators in the files union_*.go, for the repr of
// a SchemaValidator.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func (c *chainValidator) debugNode() any {
	steps := make(debugList, len(c.steps))
	for i, step := range c.steps {
		steps[i] = step
	}
	return debugVariant("Chain", "ChainValidator", debugField{"steps", steps}, debugField{"name", c.name})
}

func (j *jsonOrPython) debugNode() any {
	return debugVariant("JsonOrPython", "JsonOrPython",
		debugField{"json", j.json}, debugField{"python", j.python}, debugField{"name", j.name})
}

func (l *laxOrStrictValidator) debugNode() any {
	return debugVariant("LaxOrStrict", "LaxOrStrictValidator", debugField{"strict", l.strict},
		debugField{"lax_validator", l.laxValidator}, debugField{"strict_validator", l.strictValidator}, debugField{"name", l.name})
}

func (c *customErrorValidator) debugNode() any {
	return debugVariant("CustomError", "CustomErrorValidator",
		debugField{"validator", c.validator}, debugField{"custom_error", c.customError}, debugField{"name", c.name})
}

func (c *customError) debugNode() any {
	if c.typ.kind == kindCustomError {
		return debugVariant("Custom", "PydanticCustomError",
			debugField{"error_type", c.typ.data.fields[0].text},
			debugField{"message_template", c.typ.data.fields[1].text},
			debugField{"context", debugOptional(c.typ.data.context)})
	}
	return debugVariant("KnownError", "PydanticKnownError", debugField{"error_type", debugErrorType(c.typ)})
}

// debugErrorType is the Debug of an ErrorType.
func debugErrorType(t errorType) any {
	info := &errorInfos[t.kind]
	context := vm.NULL
	if t.data != nil {
		context = t.data.context
	}
	fields := []debugField{{"context", debugOptional(context)}}
	for i := range info.fields {
		fields = append(fields, debugField{info.fields[i].name, debugErrorField(&t.data.fields[i], info.fields[i].kind)})
	}
	return debugStruct{info.item, fields}
}

// debugErrorField is the Debug of the value c of an error type.
func debugErrorField(c *ctxValue, kind fieldKind) any {
	var value any = c.v
	switch {
	case c.kind == ctxNone:
		return debugNone
	case kind == fieldObject:
		return debugSome{value}
	case c.kind == ctxText:
		value = c.text
		if kind == fieldNumber {
			value = debugTuple{"String", []any{value}}
		}
	case vm.PyFloat_Check(c.v):
		value = debugTuple{"Float", []any{vm.PyFloat_AS_DOUBLE(c.v)}}
	default:
		n, overflow := vm.PyLong_AsLongAndOverflow(c.v)
		value = n
		if overflow != 0 {
			big, _ := vm.PyLong_AsBigCopy(c.v)
			value = big
		}
		if kind == fieldNumber {
			value = debugTuple{"Int", []any{value}}
		}
	}
	if kind == fieldOptionalUsize {
		value = debugSome{value}
	}
	return value
}

// debugOptionalError is an Option<CustomError>.
func debugOptionalError(c *customError) any {
	if c == nil {
		return debugNone
	}
	return debugSome{c}
}

func (d *defaultType) debugNode() any {
	switch d.kind {
	case defaultObject:
		return debugTuple{"Default", []any{d.value}}
	case defaultFactory:
		return debugTuple{"DefaultFactory", []any{d.value, d.takesData}}
	}
	return debugNone
}

func (w *withDefaultValidator) debugNode() any {
	return debugVariant("WithDefault", "WithDefaultValidator", debugField{"default", &w.def},
		debugField{"on_error", [...]debugRaw{onErrorRaise: "Raise", onErrorOmit: "Omit", onErrorDefault: "Default"}[w.onError]},
		debugField{"validator", w.validator}, debugField{"validate_default", w.validateDefault},
		debugField{"copy_default", w.copyDefault}, debugField{"name", w.name}, debugField{"undefined", w.undefined})
}

func (u *unionValidator) debugNode() any {
	mode := debugRaw("Smart")
	if u.leftToRight {
		mode = "LeftToRight"
	}
	choices := make(debugList, len(u.choices))
	for i, c := range u.choices {
		label := any(debugNone)
		if c.hasLabel {
			label = debugSome{c.label}
		}
		choices[i] = debugTuple{"", []any{c.validator, label}}
	}
	return debugVariant("Union", "UnionValidator", debugField{"mode", mode}, debugField{"choices", choices},
		debugField{"custom_error", debugOptionalError(u.customError)}, debugField{"name", u.name})
}

func (t *taggedUnionValidator) debugNode() any {
	return debugVariant("TaggedUnion", "TaggedUnionValidator", debugField{"discriminator", t.discriminator},
		debugField{"lookup", t.lookup}, debugField{"from_attributes", t.fromAttributes},
		debugField{"custom_error", debugOptionalError(t.customError)}, debugField{"tags_repr", t.tagsRepr},
		debugField{"discriminator_repr", t.discriminatorRepr}, debugField{"name", t.name})
}

func (d *discriminator) debugNode() any {
	if !d.function.IsNULL() {
		return debugTuple{"Function", []any{d.function}}
	}
	text := func(item *pathItem) any { return debugTuple{"PathItemString", []any{item.text}} }
	paths := make(debugList, len(d.paths))
	for i := range d.paths {
		p := &d.paths[i]
		rest := make(debugList, len(p.rest))
		for j := range p.rest {
			switch item := &p.rest[j]; item.kind {
			case pathStr:
				rest[j] = debugTuple{"S", []any{text(item)}}
			case pathPos:
				rest[j] = debugTuple{"Pos", []any{item.n}}
			case pathNeg:
				rest[j] = debugTuple{"Neg", []any{item.n}}
			}
		}
		paths[i] = debugStruct{"LookupPath", []debugField{{"first_item", text(&p.first)}, {"rest", rest}}}
	}
	return debugTuple{"LookupPaths", []any{paths}}
}
