package aot

import "slices"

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
// A container that the code did not make has a site too, at the instruction
// that loads it from where other code finds it as well: an attribute, a
// variable of a module, a parameter (place). What the code stores into such a
// container it tells the place after its analysis (itemSites.tell).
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
	// places are those from which the containers come that the code did not
	// make, kind is what they are, and putKey and put are the types of what
	// the code itself stores.
	places      []place
	kind        Kind
	putKey, put Type
}

// A place is where code finds a container that other code uses too.
type place interface {
	// holds is the type of what the place holds.
	holds() Type
	// learn says that code stores what the type t says into a container of the
	// place, and assume that its items are so while no code is seen to store
	// any. Both have the code analyzed again that this concerns.
	learn(p *picker, t Type)
	assume(p *picker, t Type)
}

// itemsOf is the place of the containers that are the items, or the values, of
// a container of the kind in the place of.
type itemsOf struct {
	of   place
	kind Kind
}

func (x itemsOf) learn(p *picker, t Type)  { x.of.learn(p, containerOf(x.kind, Type{}, t)) }
func (x itemsOf) assume(p *picker, t Type) { x.of.assume(p, containerOf(x.kind, Type{}, t)) }

func (x itemsOf) holds() Type {
	t := x.of.holds()
	if t.Kind == KindOptional {
		t = *t.Elem
	}
	if t.Kind != x.kind {
		return Type{}
	}
	return *t.Elem
}

// containerOf returns the type of a list, a dict or a set with items, or keys
// and values, of the types key and elem.
func containerOf(kind Kind, key, elem Type) Type {
	t := Type{Kind: kind, Elem: &elem}
	if kind == KindDict {
		t.Key = &key
	}
	return t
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
// a key of the type Key, for a dict, and an item of the type Elem. There says
// that it has them already: other code has stored them.
type learned struct {
	Into, Key, Elem Type
	There           bool
}

// itemSites are the sites of the code of an analysis.
type itemSites struct {
	// at are the sites by their instructions.
	at map[siteAt]*site
	// waiting are the instructions that read an item before the analysis has
	// seen what the container holds, with the site of it, or nil. Nothing goes
	// on after them until then.
	waiting map[int]*site
	// anything is set when an item of which nothing is known is any object.
	anything bool
	// found are the sites of the containers that the code finds in places.
	// wanted are the places of those of which it reads an item before anything
	// is known of it.
	found  []*site
	wanted []place
}

// siteAt names a site: the instruction, or -1-r for the parameter in register
// r, and the depth of the container in the one that the instruction loads.
type siteAt struct{ pc, depth int }

// site returns the site at, which it makes when there is none.
func (w *itemSites) site(at siteAt, kind Kind) *site {
	s := w.at[at]
	if s == nil {
		s = &site{makers: []int{at.pc}, kind: kind}
		if w.at == nil {
			w.at = map[siteAt]*site{}
		}
		w.at[at] = s
	}
	return s
}

// made returns the type of the container of the given kind that the
// instruction makes, with keys and items of the types key and elem and what
// else the code stores into it, and what that teaches its site.
func (st *state) made(kind Kind, key, elem Type) (Type, []learned) {
	t := st.a.items.site(siteAt{st.pc, 0}, kind).container(kind, key, elem)
	return t, []learned{{Into: t, Key: key, Elem: elem}}
}

// container returns the type of a container of the site with keys and items of
// the types key and elem and what the site knows.
func (s *site) container(kind Kind, key, elem Type) Type {
	root := s.root()
	t := containerOf(kind, Join(root.key, key), Join(root.elem, elem))
	t.site = s
	return t.cut(maxTypeDepth)
}

// shared returns the type of a value of the type t that the code finds in the
// place from, at the instruction pc: a container of a site when it is one, and
// t otherwise.
func (w *itemSites) shared(pc int, from place, t Type) (Type, []learned) {
	return w.sharedAt(siteAt{pc, 0}, from, t, nil)
}

func (w *itemSites) sharedAt(at siteAt, from place, t Type, ls []learned) (Type, []learned) {
	switch t.Kind {
	case KindOptional:
		u, ls := w.sharedAt(at, from, *t.Elem, ls)
		return OptionalOf(u), ls
	case KindList, KindSet, KindDeque, KindDict:
	default:
		return t, ls
	}
	var key Type
	if t.Key != nil {
		key = *t.Key
	}
	elem, ls := w.sharedAt(siteAt{at.pc, at.depth + 1}, itemsOf{from, t.Kind}, *t.Elem, ls)
	s := w.site(at, t.Kind)
	if root := s.root(); !slices.Contains(root.places, from) {
		root.places, w.found = append(root.places, from), append(w.found, s)
	}
	u := s.container(t.Kind, key, elem)
	return u, append(ls, learned{Into: u, Key: key, Elem: elem, There: true})
}

// tell tells the places of the containers what the code stores into them.
func (w *itemSites) tell(p *picker) {
	told := map[*site]bool{}
	for _, s := range w.found {
		s = s.root()
		if told[s] || s.putKey.Kind == KindNever && s.put.Kind == KindNever {
			continue
		}
		told[s] = true
		t := containerOf(s.kind, s.putKey, s.put).bare()
		for _, x := range s.places {
			x.learn(p, t)
		}
	}
	p.wanted = append(p.wanted, w.wanted...)
}

// remade is made for a container that is a new one with the items of
// another, of the type t: a copy, a slice, the result of a call. Any other type is returned as
// it is.
func (st *state) remade(t Type) (Type, []learned) {
	switch t.Kind {
	case KindList, KindSet, KindDeque:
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
		again = w.teach(l.Into, l.Key, l.Elem, l.There, again)
	}
	return again
}

// teach is learn for one container of the type into. It adds to again.
func (w *itemSites) teach(into, key, elem Type, there bool, again []int) []int {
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
		if !there {
			s.put, s.putKey = Join(s.put, elem).cut(maxTypeDepth), Join(s.putKey, key).cut(maxTypeDepth)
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
		return w.teach(u, tk, *t.Elem, false, again)
	case u.site == nil:
		return w.teach(t, uk, *u.Elem, false, again)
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
	x.put, x.putKey = Join(x.put, y.put).cut(maxTypeDepth), Join(x.putKey, y.putKey).cut(maxTypeDepth)
	for _, p := range y.places {
		if !slices.Contains(x.places, p) {
			x.places = append(x.places, p)
		}
	}
	return w.unite(elem, y.elem, w.unite(key, y.key, again))
}

// settle is called when the types no longer change. While an instruction
// waits for an item of a container into which nothing was stored, it makes
// these items any object, for one container at a time, since another may
// learn from it. It returns the instructions to look at again. While the types
// of the program grow, one that waits for what other code stores goes on
// waiting: that code is analyzed again when the place learns it.
func (w *itemSites) settle(growing bool) []int {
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
		if s.elem.Kind == KindNever && growing && len(s.places) > 0 {
			w.wanted = append(w.wanted, s.places...)
			continue
		}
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
