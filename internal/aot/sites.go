package aot

// This file finds what the containers that the code makes are meant to hold.
//
// The type of `[]` says nothing of its items: what is stored into the list
// later does, wherever the list has gone by then. So each instruction that
// makes a container has a site, its type names the site, and a store into a
// container whose type names one teaches the site a type (opInfo.Learns).
// When a site learns something, the instruction that made the container is
// looked at again, and the wider type flows along the ways that the container
// takes. Two sites whose containers can be in one variable become one.
//
// All of this is a hint, like every type of an item: the compiled code tests
// the items that it reads. A store that the analysis does not see, or one that
// it takes for a store into another list, makes the code slower, not wrong.

// A site is where the code makes a container.
type site struct {
	// joined is the site that this one has become a part of, or nil.
	joined *site
	// key and elem are the types of the keys of the dict and of the values,
	// or items, that the code stores: KindNever before it stores any.
	key, elem Type
	// makers are the instructions whose containers these are.
	makers []int
}

func (s *site) root() *site {
	for s.joined != nil {
		s = s.joined
	}
	return s
}

// learnedFrom says that the container of the type t gets what one of the type
// from has, a container of the same kind.
func learnedFrom(t, from Type) learned {
	l := learned{Into: t, Elem: *from.Elem}
	if from.Key != nil {
		l.Key = *from.Key
	}
	return l
}

// learned is what an instruction teaches: a container of the type Into gets
// a key of the type Key, for a dict, and an item of the type Elem.
type learned struct{ Into, Key, Elem Type }

// itemSites are the sites of the code of an analysis.
type itemSites struct {
	// at are the sites by their instructions.
	at map[int]*site
	// waiting are the instructions that read an item before the analysis has
	// seen what the container holds, with the site of it, or nil. Nothing goes
	// on after them until then.
	waiting map[int]*site
	// anything is set when an item of which nothing is known is any object.
	anything bool
}

// made returns the type of the container of the given kind that the
// instruction makes, with keys and items of the types key and elem and what
// else the code stores into it, and what that teaches its site.
func (st *state) made(kind Kind, key, elem Type) (Type, []learned) {
	w := &st.a.items
	s := w.at[st.pc]
	if s == nil {
		s = &site{makers: []int{st.pc}}
		if w.at == nil {
			w.at = map[int]*site{}
		}
		w.at[st.pc] = s
	}
	root := s.root()
	t := Type{Kind: kind, site: s}
	e := Join(root.elem, elem)
	t.Elem = &e
	if kind == KindDict {
		k := Join(root.key, key)
		t.Key = &k
	}
	return t.cut(maxTypeDepth), []learned{{t, key, elem}}
}

// remade is made for a container that is a new one with the items of
// another, of the type t: a copy, a slice, the result of a call. Any other type is returned as
// it is.
func (st *state) remade(t Type) (Type, []learned) {
	switch t.Kind {
	case KindList, KindSet:
		return st.made(t.Kind, Type{}, *t.Elem)
	case KindDict:
		return st.made(t.Kind, *t.Key, *t.Elem)
	}
	return t, nil
}

// item returns the type of an item of the container c, whose type says t. It
// returns false when the analysis has not seen yet what the container holds:
// nothing goes on after the instruction then (notYet).
func (st *state) item(c, t Type) (Type, bool) {
	w := &st.a.items
	switch {
	case t.Kind != KindNever:
		return t, true
	case w.anything:
		return TypeObject, true
	}
	if w.waiting == nil {
		w.waiting = map[int]*site{}
	}
	w.waiting[st.pc] = c.site
	return TypeObject, false
}

// itemOr is the join of an item of a container, whose type says t, and other,
// which the instruction gives where there is none. While nothing is stored it
// is other alone: the code is looked at again when something is.
func itemOr(t, other Type) Type {
	if t.Kind == KindNever {
		return other
	}
	return Join(t, other)
}

// notYet is the opInfo of an instruction after which nothing goes on yet.
var notYet = opInfo{NoNext: true, NoJump: true}

// learn teaches the sites what the instruction said of which has the form f,
// and returns the instructions to look at again.
func (w *itemSites) learn(ls []learned) (again []int) {
	for _, l := range ls {
		again = w.teach(l.Into, l.Key, l.Elem, again)
	}
	return again
}

// teach is learn for one container of the type into. It adds to again.
func (w *itemSites) teach(into, key, elem Type, again []int) []int {
	if into.Kind == KindOptional {
		into = *into.Elem
	}
	if into.Elem == nil || into.Kind == KindTuple {
		return again
	}
	holds, keys := *into.Elem, Type{}
	if into.Key != nil {
		keys = *into.Key
	}
	if into.site != nil {
		s := into.site.root()
		holds, keys = s.elem, s.key
		e, k := Join(holds, elem).cut(maxTypeDepth), Join(keys, key).cut(maxTypeDepth)
		if !e.Equal(holds) || !k.Equal(keys) {
			s.elem, s.key = e, k
			again = append(again, s.makers...)
		}
	}
	// What is stored is one of the items from now on.
	return w.unite(holds, elem, w.unite(keys, key, again))
}

// unite says that a value of the type t and one of the type u can be the same
// object: what is stored into one is stored into the other.
func (w *itemSites) unite(t, u Type, again []int) []int {
	if t.Kind == KindOptional {
		t = *t.Elem
	}
	if u.Kind == KindOptional {
		u = *u.Elem
	}
	if t.Kind != u.Kind || t.Elem == nil || u.Elem == nil {
		return again
	}
	var tk, uk Type
	if t.Key != nil && u.Key != nil {
		tk, uk = *t.Key, *u.Key
	}
	switch {
	case t.site == nil && u.site == nil:
		if t.Items != nil && len(t.Items) == len(u.Items) {
			for i := range t.Items {
				again = w.unite(t.Items[i], u.Items[i], again)
			}
			return again
		}
		return w.unite(*t.Elem, *u.Elem, w.unite(tk, uk, again))
	case t.site == nil:
		return w.teach(u, tk, *t.Elem, again)
	case u.site == nil:
		return w.teach(t, uk, *u.Elem, again)
	}
	x, y := t.site.root(), u.site.root()
	if x == y {
		return again
	}
	y.joined = x
	elem, key := x.elem, x.key
	x.elem, x.key = Join(elem, y.elem).cut(maxTypeDepth), Join(key, y.key).cut(maxTypeDepth)
	if !x.elem.Equal(elem) || !x.key.Equal(key) {
		again = append(again, x.makers...)
	}
	if !x.elem.Equal(y.elem) || !x.key.Equal(y.key) {
		again = append(again, y.makers...)
	}
	x.makers = append(x.makers, y.makers...)
	return w.unite(elem, y.elem, w.unite(key, y.key, again))
}

// settle is called when the types no longer change. While an instruction
// waits for an item of a container into which nothing was stored, it makes
// these items any object, for one container at a time, since another may
// learn from it. It returns the instructions to look at again.
func (w *itemSites) settle() []int {
	for len(w.waiting) > 0 {
		pc := -1
		for at := range w.waiting {
			if pc < 0 || at < pc {
				pc = at
			}
		}
		s := w.waiting[pc]
		delete(w.waiting, pc)
		if s == nil {
			// No instruction of this code made the container, such as an empty
			// tuple.
			w.anything = true
			return []int{pc}
		}
		again := []int{pc}
		s = s.root()
		if s.elem.Kind == KindNever {
			s.elem = TypeObject
			if s.key.Kind == KindNever {
				s.key = TypeObject
			}
			again = append(again, s.makers...)
		}
		return again
	}
	return nil
}

// bare returns t without the sites in it, for the other code objects that
// learn it.
func (t Type) bare() Type {
	t.site = nil
	if t.Elem != nil {
		e := t.Elem.bare()
		t.Elem = &e
	}
	if t.Key != nil {
		k := t.Key.bare()
		t.Key = &k
	}
	if t.Items != nil {
		items := make([]Type, len(t.Items))
		for i, x := range t.Items {
			items[i] = x.bare()
		}
		t.Items = items
	}
	return t
}
