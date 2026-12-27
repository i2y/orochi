package aot

import (
	"slices"
	"strings"
)

// This file guesses what an object is of which nothing is known, by the names of
// the attributes and the methods that the code asks it for. The code tests the
// answer in any case, so a wrong guess makes it slower, not wrong.

// withAttr returns the classes of the program whose objects have the attribute
// name, without those that derive from another one of them.
func (t *classTable) withAttr(name string) []*class {
	if t == nil {
		return nil
	}
	cs, ok := t.withAttrs[name]
	if !ok {
		cs = t.roots(func(c *class) bool { return c.attrs[name] != nil })
		t.withAttrs[name] = cs
	}
	return cs
}

// withMethod is withAttr for the method name. It is nil when a builtin type has
// such a method too, so that the name says little.
func (t *classTable) withMethod(name string) []*class {
	if t == nil || builtinMethods[name] || strings.HasPrefix(name, "__") {
		return nil
	}
	cs, ok := t.withMethods[name]
	if !ok {
		cs = t.roots(func(c *class) bool { return c.defs[name] != nil })
		t.withMethods[name] = cs
	}
	return cs
}

func (t *classTable) roots(has func(c *class) bool) []*class {
	var cs []*class
	for _, c := range t.order {
		if has(c) && !slices.ContainsFunc(c.mro, func(k *class) bool { return k != c && has(k) }) {
			cs = append(cs, c)
		}
	}
	return cs
}

// unknownField returns the type of the attribute name of the object in register
// r, of which nothing is known, and the class that has the attribute when only
// one and those that derive from it do. ok is false when the program has no such
// attribute of instances.
func (st *state) unknownField(name string) (c *class, t Type, ok bool) {
	st.a.uses(fieldFact{nil, name})
	cs := st.a.mod.classes.withAttr(name)
	for _, k := range cs {
		if k.enum && k.attrs[name].value.Kind != KindNever {
			return nil, Type{}, false // a member, which code reads from the class
		}
		x, ok := st.a.field(k, name)
		if !ok {
			return nil, Type{}, false
		}
		t = Join(t, x)
	}
	if len(cs) == 1 {
		c = cs[0]
	}
	return c, t, len(cs) > 0
}

// unknownMethod returns what the method name of an object is of which nothing is
// known, and the class that has it when only one and those that derive from it
// do.
func (t *classTable) unknownMethod(name string) (*boundMethod, *class) {
	cs := t.withMethod(name)
	switch len(cs) {
	case 0:
		return nil, nil
	case 1:
		m, _ := t.boundMethod(cs[0], name, false)
		return m, cs[0]
	}
	key := "*." + name
	if m := t.bound[key]; m != nil {
		return m, nil
	}
	all := &boundMethod{class: cs[0], name: name, any: true}
	for i, c := range cs {
		m, _ := t.boundMethod(c, name, false)
		if m == nil || i > 0 && m.static != all.static || len(all.refs)+len(m.refs) > maxOverrides {
			return nil, nil
		}
		all.static, all.refs = m.static, append(all.refs, m.refs...)
	}
	t.bound[key] = all
	return all, nil
}

// builtinMethods are the names of the methods of the builtin types that
// programs use most, and of files, deques and regular expressions.
var builtinMethods = func() map[string]bool {
	names := map[string]bool{}
	for name := range strings.FieldsSeq(`
		append appendleft extend extendleft insert pop popleft remove clear index count sort reverse copy rotate
		get items keys values setdefault update popitem fromkeys
		add discard union difference intersection symmetric_difference issubset issuperset isdisjoint
		intersection_update difference_update symmetric_difference_update
		capitalize casefold center encode decode endswith startswith expandtabs find rfind rindex format format_map
		isalnum isalpha isascii isdecimal isdigit isidentifier islower isnumeric isprintable isspace istitle isupper
		join ljust rjust lower upper lstrip rstrip strip partition rpartition replace split rsplit splitlines
		swapcase title translate zfill removeprefix removesuffix maketrans hex
		bit_length bit_count to_bytes from_bytes as_integer_ratio is_integer conjugate
		read readline readlines write writelines close flush seek tell truncate fileno isatty
		send throw group groups match search sub findall finditer fullmatch start end span
	`) {
		names[name] = true
	}
	return names
}()
