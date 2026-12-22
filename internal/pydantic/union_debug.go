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
		var value any
		switch c := &t.data.fields[i]; {
		case c.kind == ctxNone:
			value = debugNone
		case c.kind == ctxText:
			value = c.text
		case vm.PyFloat_Check(c.v):
			value = debugTuple{"Float", []any{vm.PyFloat_AS_DOUBLE(c.v)}}
		case vm.PyLong_Check(c.v):
			n, _ := vm.PyLong_AsLongAndOverflow(c.v)
			value = n
			if info.fields[i].kind == fieldNumber {
				value = debugTuple{"Int", []any{n}}
			}
		default:
			value = c.v
		}
		fields = append(fields, debugField{info.fields[i].name, value})
	}
	return debugStruct{info.item, fields}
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
