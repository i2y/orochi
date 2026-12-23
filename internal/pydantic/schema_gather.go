// Translates src/schema_gather.rs: how Pydantic finds, in a core schema, the
// references to definitions that it can replace by the definition.
//
// The traversal is depth-first, with a stack of its own, so that no schema is
// too deep, and never changes the schema.

package pydantic

import "github.com/i2y/orochi/internal/vm"

/* ----- MissingDefinitionError */

// missingDefinitionObject is MissingDefinitionError.
type missingDefinitionObject struct {
	vm.BaseExceptionObject
	schemaReference Value
}

var missingDefinitionNew = signature{
	function:       "MissingDefinitionError.__new__",
	positional:     []string{"schema_reference"},
	positionalOnly: 1,
	required:       1,
}

func init() {
	registerClass(classMissingDefinitionError, &classSpec{
		name:          "MissingDefinitionError",
		module:        gatherModuleName,
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_LookupError },
		basicsize:     80,
		layout:        vm.ExceptionLayoutOf[missingDefinitionObject](),
		textSignature: "(schema_reference, /)",
		doc:           "A reference was pointing to a non-existing core schema.",
		slots: func(t *vm.TypeObject) {
			t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				var a [1]Value
				if !missingDefinitionNew.parseTuple(ts, args, kwds, a[:]) {
					return vm.NULL
				}
				self := newException(ts, t)
				if !self.IsNULL() {
					vm.ObjectOf[missingDefinitionObject](self).schemaReference = a[0]
				}
				return self
			}
			t.TpMembers = []vm.PyMemberDef{{
				Name: "schema_reference",
				Get: func(_ *TS, self Value) Value {
					return vm.ObjectOf[missingDefinitionObject](self).schemaReference
				},
				ReadOnly: true,
			}}
		},
	})
	registerFunction(&vm.PyMethodDef{
		MlName:  "gather_schemas_for_cleaning",
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth:  vm.MethFastcallKw(gatherSchemasForCleaning),
		MlDoc: `gather_schemas_for_cleaning(schema, definitions)
--

Traverse the core schema and definitions and return the necessary information for schema cleaning,
as a ` + "`(collected_references, deferred_discriminator_schemas)`" + ` tuple.

During the core schema traversing, any ` + "`'definition-ref'`" + ` schema is:

- Validated: the reference must point to an existing definition. If this is not the case, a
  ` + "`MissingDefinitionError`" + ` exception is raised.
- Stored in the context: the actual reference is stored in the context. Depending on whether
  the ` + "`'definition-ref'`" + ` schema is encountered more than once, the schema itself is also
  saved in the context to be inlined (i.e. replaced by the definition it points to).`,
	})
}

/* ----- the schemas in a schema */

// gatherChildren are the schemas in a schema, in the order of the traversal.
type gatherChildren []Value

// extend is extend_from_iterable.
func (c *gatherChildren) extend(ts *TS, iterable Value) bool {
	switch {
	case vm.PyList_CheckExact(iterable):
		*c = append(*c, vm.ObjectOf[vm.ListObject](iterable).ObItem...)
		return true
	case vm.PyTuple_CheckExact(iterable):
		*c = append(*c, vm.ObjectOf[vm.TupleObject](iterable).ObItem...)
		return true
	}
	it := vm.PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return false
	}
	for {
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		item := vm.PyIter_Next(ts, it)
		if item.IsNULL() {
			return vm.PyErr_Occurred(ts) == nil
		}
		*c = append(*c, item)
	}
}

// optional is child_optional: schema[key], if it is there.
func (c *gatherChildren) optional(ts *TS, schema Value, key internedString) bool {
	v, ok := schemaGet(ts, schema, key)
	if ok && !v.IsNULL() {
		*c = append(*c, v)
	}
	return ok
}

// required is child_required: schema[key].
func (c *gatherChildren) required(ts *TS, schema Value, key internedString) bool {
	v, ok := schemaReq(ts, schema, key)
	if ok {
		*c = append(*c, v)
	}
	return ok
}

// allOptional is children_optional: the items of schema[key], if it is there.
func (c *gatherChildren) allOptional(ts *TS, schema Value, key internedString) bool {
	v, ok := schemaGet(ts, schema, key)
	if !ok || v.IsNULL() {
		return ok
	}
	return c.extend(ts, v)
}

// allRequired is children_required: the items of schema[key].
func (c *gatherChildren) allRequired(ts *TS, schema Value, key internedString) bool {
	v, ok := schemaReq(ts, schema, key)
	return ok && c.extend(ts, v)
}

// valuesRequired is children_values_required: the values of schema[key].
func (c *gatherChildren) valuesRequired(ts *TS, schema Value, key internedString) bool {
	v, ok := schemaReq(ts, schema, key)
	if !ok {
		return false
	}
	if vm.PyDict_CheckExact(v) {
		var key, value Value
		for pos := 0; vm.PyDict_Next(v, &pos, &key, &value); {
			*c = append(*c, value)
		}
		return true
	}
	values := vm.PyObject_CallMethodNoArgs(ts, v, strValues.value(ts))
	return !values.IsNULL() && c.extend(ts, values)
}

// arguments is children_arguments: the schemas of the parameters.
func (c *gatherChildren) arguments(ts *TS, schema Value) bool {
	var parameters gatherChildren
	if !parameters.allRequired(ts, schema, strArgumentsSchema) {
		return false
	}
	for _, parameter := range parameters {
		d, ok := asDict(ts, parameter)
		if !ok || !c.required(ts, d, strSchema) {
			return false
		}
	}
	return true
}

// unionChoices are the schemas of the choices of a union.
func (c *gatherChildren) unionChoices(ts *TS, schema Value) bool {
	start := len(*c)
	if !c.allRequired(ts, schema, strChoices) {
		return false
	}
	choices := (*c)[start:]
	for i, choice := range choices {
		if vm.PyTuple_Check(choice) {
			// The schema and its label.
			if choices[i] = vm.PyObject_GetItem(ts, choice, vm.PyLong_FromLong(0)); choices[i].IsNULL() {
				return false
			}
		}
	}
	return true
}

// collect is collect_child_schemas: the schemas in schema, which has the type
// typ, but for the one in serialization. It returns false with an exception set
// on failure.
func (c *gatherChildren) collect(ts *TS, schema Value, typ string) bool {
	switch typ {
	case "definitions":
		return c.required(ts, schema, strSchema) && c.allRequired(ts, schema, strDefinitions)
	case "list", "deque", "set", "frozenset", "generator":
		return c.optional(ts, schema, strItemsSchema)
	case "tuple":
		return c.allOptional(ts, schema, strItemsSchema)
	case "dict", "frozendict", "ordered-dict", "counter":
		return c.optional(ts, schema, strKeysSchema) && c.optional(ts, schema, strValuesSchema)
	case "union":
		return c.unionChoices(ts, schema)
	case "tagged-union":
		return c.valuesRequired(ts, schema, strChoices)
	case "chain":
		return c.allRequired(ts, schema, strSteps)
	case "lax-or-strict":
		return c.required(ts, schema, strLaxSchema) && c.required(ts, schema, strStrictSchema)
	case "json-or-python":
		return c.required(ts, schema, strJsonSchema) && c.required(ts, schema, strPythonSchema)
	case "model-fields", "typed-dict":
		return c.optional(ts, schema, strExtrasSchema) && c.allOptional(ts, schema, strComputedFields) &&
			c.valuesRequired(ts, schema, strFields)
	case "dataclass-args":
		return c.allOptional(ts, schema, strComputedFields) && c.allRequired(ts, schema, strFields)
	case "named-tuple":
		return c.allRequired(ts, schema, strFields)
	case "arguments":
		return c.arguments(ts, schema) && c.optional(ts, schema, strVarArgsSchema) &&
			c.optional(ts, schema, strVarKwargsSchema)
	case "arguments-v3":
		return c.arguments(ts, schema)
	case "call":
		return c.required(ts, schema, strArgumentsSchema) && c.optional(ts, schema, strReturnSchema)
	case "computed-field":
		return c.required(ts, schema, strReturnSchema)
	case "function-before":
		return c.optional(ts, schema, strSchema) && c.optional(ts, schema, strJsonSchemaInputSchema)
	case "function-plain":
		return c.optional(ts, schema, strReturnSchema) && c.optional(ts, schema, strJsonSchemaInputSchema)
	case "function-wrap":
		return c.optional(ts, schema, strReturnSchema) && c.optional(ts, schema, strSchema) &&
			c.optional(ts, schema, strJsonSchemaInputSchema)
	}
	return c.optional(ts, schema, strSchema)
}

/* ----- the traversal */

// gatherStep is TraversalStep: a schema is entered, and left once the schemas
// in it are traversed.
type gatherStep struct {
	schema Value
	leave  bool
	// For leave: the span of the schema, and whether its metadata count.
	span     int
	metadata bool
}

// gatherSpan is the part of encountered that belongs to a schema; end is -1
// while the schema is traversed.
type gatherSpan struct{ start, end int }

// gatherContext is GatherCtx.
type gatherContext struct {
	definitions Value // a dict
	// deferred is the list of the schemas whose discriminator is applied later:
	// a key in their metadata says so.
	deferred Value
	// references is the dict of the references. The value is the schema
	// definition-ref if there is only one, which then can be inlined, and None
	// otherwise.
	references Value
	// visited has the index in spans of each schema object that was entered.
	// Models share the objects of their schemas, and to traverse them for each
	// path to them could take exponential time. But a reference that is met a
	// second time, also in a shared object, cannot be inlined: so the
	// references in the span of a schema are marked when it is met again. That
	// of a schema that is not left yet goes to the end: then a reference is
	// reachable from its own definition.
	visited     map[*vm.Object]int
	spans       []gatherSpan
	encountered []Value
	steps       []gatherStep
	children    gatherChildren // of the schema at work
}

func gatherSchemasForCleaning(ts *TS, _ Value, args []Value, kwnames *vm.TupleObject) Value {
	var a [2]Value
	if !gatherSignature.parse(ts, args, kwnames, a[:]) {
		return vm.NULL
	}
	if !vm.PyDict_Check(a[1]) {
		notInstance(ts, a[1], "dict")
		argumentError(ts, "definitions")
		return vm.NULL
	}
	c := gatherContext{
		definitions: a[1],
		deferred:    vm.ValueOf(vm.PyList_New(0)),
		references:  vm.PyDict_New(),
		visited:     make(map[*vm.Object]int, 256),
		spans:       make([]gatherSpan, 0, 256),
		steps:       make([]gatherStep, 0, 64),
	}
	if !c.run(ts, a[0]) {
		return vm.NULL
	}
	return vm.PyTuple_FromSlice([]Value{c.references, c.deferred})
}

var gatherSignature = signature{
	function:   "gather_schemas_for_cleaning",
	positional: []string{"schema", "definitions"},
	required:   2,
}

func (c *gatherContext) run(ts *TS, schema Value) bool {
	c.steps = append(c.steps, gatherStep{schema: schema})
	for len(c.steps) != 0 {
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		step := c.steps[len(c.steps)-1]
		c.steps = c.steps[:len(c.steps)-1]
		if !step.leave {
			if !c.enter(ts, step.schema) {
				return false
			}
			continue
		}
		if step.metadata && !c.readMetadata(ts, step.schema) {
			return false
		}
		c.spans[step.span].end = len(c.encountered)
	}
	return true
}

// readMetadata is traverse_metadata.
func (c *gatherContext) readMetadata(ts *TS, schema Value) bool {
	metadata, ok := schemaGet(ts, schema, strMetadata)
	if !ok || metadata.IsNULL() || vm.Is(metadata, vm.Py_None) {
		return ok
	}
	switch vm.PySequence_Contains(ts, metadata, strPydanticInternalUnionDiscriminator.value(ts)) {
	case -1:
		return false
	case 1:
		return vm.PyList_Append(ts, c.deferred, schema) == 0
	}
	return true
}

// enter schedules what is in schema.
func (c *gatherContext) enter(ts *TS, schema Value) bool {
	if index, found := c.visited[schema.O]; found {
		span := c.spans[index]
		if span.end < 0 {
			span.end = len(c.encountered)
		}
		for _, ref := range c.encountered[span.start:span.end] {
			if vm.X_Py_CheckVisit(ts) || vm.PyDict_SetItem(ts, c.references, ref, vm.Py_None) < 0 {
				return false
			}
		}
		return true
	}
	leave := gatherStep{schema: schema, leave: true, span: len(c.spans), metadata: true}
	c.visited[schema.O] = leave.span
	c.spans = append(c.spans, gatherSpan{len(c.encountered), -1})

	if _, ok := asDict(ts, schema); !ok {
		return false
	}
	typ, ok := schemaReq(ts, schema, strType)
	if !ok {
		return false
	}
	if !vm.PyUnicode_Check(typ) {
		notInstance(ts, typ, "str")
		return false
	}
	typeName, ok := strUTF8(ts, typ)
	if !ok {
		return false
	}

	c.children = c.children[:0]
	if typeName == "definition-ref" {
		leave.metadata, ok = c.enterReference(ts, schema)
	} else {
		ok = c.children.collect(ts, schema, typeName) && c.children.optional(ts, schema, strSerialization)
	}
	if !ok {
		return false
	}
	c.steps = append(c.steps, leave)
	for i := len(c.children) - 1; i >= 0; i-- {
		c.steps = append(c.steps, gatherStep{schema: c.children[i]})
	}
	return true
}

// enterReference is enter for a definition-ref. It reports whether it is the
// first one to its definition: the metadata of the others do not count.
func (c *gatherContext) enterReference(ts *TS, schema Value) (first, ok bool) {
	ref, ok := schemaReq(ts, schema, strSchemaRef)
	if !ok {
		return false, false
	}
	c.encountered = append(c.encountered, ref)
	switch vm.PyDict_Contains(ts, c.references, ref) {
	case -1:
		return false, false
	case 1:
		// Neither the one before nor this one can be inlined.
		return false, vm.PyDict_SetItem(ts, c.references, ref, vm.Py_None) == 0
	}
	var definition Value
	if vm.PyDict_GetItemRef(ts, c.definitions, ref, &definition) < 0 {
		return false, false
	}
	if definition.IsNULL() || vm.Is(definition, vm.Py_None) {
		// In a tuple: that is the arguments, also when ref is a tuple itself.
		vm.PyErr_SetObject(ts, class(ts, classMissingDefinitionError), vm.PyTuple_FromSlice([]Value{ref}))
		return false, false
	}
	if vm.PyDict_SetItem(ts, c.references, ref, schema) < 0 {
		return false, false
	}
	c.children = append(c.children, definition)
	return true, c.children.optional(ts, schema, strSerialization)
}
