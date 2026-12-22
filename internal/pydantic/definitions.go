// Translates src/definitions.rs: the validators and serializers that a schema
// shares by reference ("definitions", "definition-ref").

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// definition is one entry of a definitions table. A definition-ref keeps the
// pointer (DefinitionRef), which is also the node of the recursion guard.
//
// orochi: the crate's reference is weak, because a recursive schema would
// otherwise keep itself alive. Go's collector needs no such care, so a
// definition cannot vanish while something refers to it.
type definition[T any] struct {
	reference string
	value     T
	filled    bool

	name   string
	named  bool
	naming bool
}

// getOrInitName is get_or_init_name: the name that init gives the value, or
// "..." for a definition that is not filled or refers to itself.
func (d *definition[T]) getOrInitName(init func(value T) string) string {
	if !d.filled {
		return "..."
	}
	if d.named {
		return d.name
	}
	if d.naming {
		return "..."
	}
	d.naming = true
	d.name = init(d.value)
	d.naming = false
	d.named = true
	return d.name
}

// debugNode is the Debug of a DefinitionRef: the name only, as the definition
// can refer to itself.
func (d *definition[T]) debugNode() any {
	if d.named {
		return d.name
	}
	return "..."
}

// definitionTable is Definitions. The order is that of the first use of each
// reference; the crate's is that of a hash table with random keys.
type definitionTable[T any] struct {
	list  []*definition[T]
	index map[string]*definition[T]
}

// definitionsBuilderOf is DefinitionsBuilder.
type definitionsBuilderOf[T any] struct {
	table definitionTable[T]
	// usePrebuilt says whether the validators and serializers that complete
	// model classes have are used.
	usePrebuilt bool
	// ended is set when the build ends for another reason than an error in the
	// schema: it is too deep, or the run is over (see enterBuild).
	ended bool
	names *nameBudget
}

// enterBuild begins the build of a validator or a serializer, which the caller
// ends with vm.Py_LeaveRecursiveCall. It returns false with an exception set,
// which the builders around it let pass as it is: each level would add its
// line to the text.
//
// orochi: a schema that is too deep, or that is in itself, raises
// RecursionError, where the crate runs out of stack. A schema that has another
// one twice, which has a third one twice and so on, takes years to build,
// without Python code that could end the run.
func (b *definitionsBuilderOf[T]) enterBuild(ts *TS, where string) bool {
	if vm.X_Py_CheckVisit(ts) || vm.Py_EnterRecursiveCall(ts, where) < 0 {
		b.ended = true
		return false
	}
	return true
}

// nameBudget limits the names that validators make when they are first asked for
// them. orochi: definitions that refer to each other in a chain have names that
// hold each other, a few GB for a schema of a few MB, and no thread state to look
// at the memory limit with.
type nameBudget struct {
	left  int // bytes
	depth int // of the call
}

const maxNameDepth = 1 << 16

func newDefinitionsBuilder[T any](usePrebuilt bool) *definitionsBuilderOf[T] {
	return &definitionsBuilderOf[T]{usePrebuilt: usePrebuilt, names: &nameBudget{left: 64 << 20}}
}

// getDefinition is get_definition: the entry of reference, which may be filled
// later.
func (b *definitionsBuilderOf[T]) getDefinition(reference string) *definition[T] {
	d := b.table.index[reference]
	if d == nil {
		d = &definition[T]{reference: reference}
		if b.table.index == nil {
			b.table.index = map[string]*definition[T]{}
		}
		b.table.index[reference] = d
		b.table.list = append(b.table.list, d)
	}
	return d
}

// addDefinition is add_definition: it fills the entry of reference. It returns
// nil with SchemaError set when that is filled already.
func (b *definitionsBuilderOf[T]) addDefinition(ts *TS, reference string, value T) *definition[T] {
	d := b.getDefinition(reference)
	if d.filled {
		raiseSchemaError(ts, "Duplicate ref: `%s`", reference)
		return nil
	}
	d.value = value
	d.filled = true
	return d
}

// finish checks that every definition is filled, and returns the table; false
// with SchemaError set when one is not.
func (b *definitionsBuilderOf[T]) finish(ts *TS) (*definitionTable[T], bool) {
	for _, d := range b.table.list {
		if !d.filled {
			return nil, raiseSchemaError(ts, "Definitions error: definition `%s` was never filled", d.reference)
		}
	}
	return &b.table, true
}

// debugText is Definitions' Debug, which never spreads over lines.
func (t *definitionTable[T]) debugText() string {
	var b strings.Builder
	b.WriteByte('[')
	for i, d := range t.list {
		if i != 0 {
			b.WriteString(", ")
		}
		b.WriteString(debugText(d.value, false))
	}
	b.WriteByte(']')
	return b.String()
}
