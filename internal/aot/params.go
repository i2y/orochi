package aot

import "slices"

// This file chooses the types of the parameters that no annotation gives:
// those that a run of the program recorded (profile.go), and else those that
// the calls in the program's own code have, module code included, which grow
// with the other facts of the fixed point (fixpoint.go).
//
// A type that is chosen is a guess. A call from the interpreter enters the
// compiled code when the arguments pass the guards of the parameters
// (aotrt.Func.Args), and runs in the interpreter otherwise; a call from
// compiled code passes only arguments whose types its analysis knows. So a
// wrong guess costs speed and never correctness, and what remains is that it
// must not cost a function that would compile without it. That is what the
// steps of a candidate are for.

// guessStep says which types the parameters of a candidate have, of its
// guesses (candidate.guess) and the types that the def gives (candidate.base).
// It only grows, so that analyzePickUnits ends.
type guessStep uint8

const (
	// guessNone: the types of the def, as there is no guess.
	guessNone guessStep = iota
	// guessOpen: the guesses.
	guessOpen
	// guessWide: a call in compiled code has other arguments, and their
	// parameters have the types of the def. If the function does not compile
	// so, the call gains nothing: the guesses again.
	guessWide
	// guessKept: the guesses, and calls with other arguments are not compiled.
	guessKept
	// guessLost: the types of the def, since the function does not compile
	// with the guesses.
	guessLost
	// guessEvidence: the function compiles with neither. The guesses are what
	// its values most likely are, which the functions that it calls learn
	// from.
	guessEvidence
)

// inferParams has the fixed point find the types of the parameters of the
// candidates whose def and whose record say nothing of them.
func inferParams(units []*pickUnit) {
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.def.node == nil || c.step != guessNone {
				continue
			}
			open := make([]bool, len(c.params))
			for i, t := range c.params {
				kind := c.def.sig[i].kind
				open[i] = t.Kind == KindObject && kind != paramArgs && kind != paramKwargs
			}
			if slices.Contains(open, true) {
				c.base, c.open, c.seed = c.params, open, make([]Type, len(open))
				c.step = guessOpen
			}
		}
	}
}

// begin gives the open parameters of c the types that they start a fixed
// point with: none, or what the one before found out too late.
func (c *candidate) begin() {
	c.called, c.settled, c.put = false, nil, nil
	if c.open == nil {
		return
	}
	c.found = make([]Type, len(c.open))
	c.params = slices.Clone(c.params)
	for i, open := range c.open {
		if open {
			c.params[i] = c.seed[i]
		}
	}
}

// paramOf is the place of the arguments for the parameter i of a candidate.
type paramOf struct {
	c *candidate
	i int
}

func (x paramOf) holds() Type { return x.c.params[x.i] }

func (x paramOf) learn(p *picker, t Type) {
	c := x.c
	if c.put == nil {
		c.put = make([]Type, len(c.params))
	}
	if t := Join(c.put[x.i], t).cut(maxTypeDepth); !t.Equal(c.put[x.i]) {
		c.put[x.i] = t
		p.changed(c)
	}
}

func (x paramOf) assume(p *picker, t Type) {
	x.c.params = slices.Clone(x.c.params)
	x.c.params[x.i] = Join(x.c.params[x.i], t)
	p.push(x.c)
	p.changed(x.c)
}

// ready reports whether each parameter of c has a type. Before that the code
// is not analyzed: what followed from a part of them could be wrong.
func (c *candidate) ready() bool {
	return !slices.ContainsFunc(c.params, func(t Type) bool { return t.Kind == KindNever })
}

// learns reports whether an argument of the type t says something of the
// parameter i of c.
func (c *candidate) learns(i int, t Type) bool {
	if c.open == nil || !c.open[i] || t.Kind == KindNever || t.Kind == KindObject && !t.num {
		return false
	}
	return t.num || t.Kind == KindNone || layouts[t.Kind].arg != ""
}

// learn joins the types args of the arguments of a call into the types of the
// open parameters of c, in the fixed point. An argument of which nothing is
// known says nothing, and one that no guard can test makes no guess. One that is
// an int or a float says that the ints of the other calls are no guess.
func (p *picker) learn(c *candidate, args []Type) {
	if changed := p.learnTypes(c, args); changed || !c.called {
		c.called = true
		p.push(c)
		p.changed(c)
	}
}

// learnTypes joins the types args into those of the parameters, for learn, and
// reports whether one has changed.
func (p *picker) learnTypes(c *candidate, args []Type) bool {
	changed := false
	for i, t := range args {
		if !c.learns(i, t) {
			continue
		}
		if c.settled != nil && c.settled[i] {
			c.found[i] = Join(c.found[i], t)
			continue
		}
		if t := Join(c.params[i], t); !t.Equal(c.params[i]) {
			c.params[i], changed = t, true
		}
	}
	return changed
}

// settle gives the open parameters without a type, when the fixed point has
// come to rest, that of their defaults or else any object, and reports whether
// there are any. With uncalled it does so only for the functions that no code
// calls, which come first: the functions that they call may learn from them.
// None alone is no guess: the other value is what the code is for.
func (p *picker) settle(uncalled bool) bool {
	settled := false
	for _, unit := range p.units {
		for _, c := range unit.cands {
			if c.open == nil || uncalled && c.called {
				continue
			}
			if c.settled == nil {
				c.settled = make([]bool, len(c.open))
			}
			for i, t := range c.params {
				if !c.open[i] || c.settled[i] || t.Kind != KindNever && t.Kind != KindNone {
					continue
				}
				c.settled[i], settled = true, true
				c.params[i] = Type{Kind: KindObject, none: t.Kind == KindNone}
				if t, ok := c.def.sig[i].defaultType(); ok && t.Kind != KindNone && layouts[t.Kind].arg != "" {
					c.params[i] = t
				}
				p.push(c)
				p.changed(c)
			}
		}
	}
	return settled
}

// late reports whether the fixed point found a type for a parameter after it
// had settled for any object, which the next one starts with.
func (c *candidate) late() bool {
	late := false
	for i, settled := range c.settled {
		if !settled || !c.open[i] {
			continue
		}
		if t := c.found[i]; c.params[i].Kind == KindObject && t.Kind != KindNever && t.Kind != KindObject && t.Kind != KindNone {
			late = true
		}
		c.seed[i] = Join(c.seed[i], c.found[i])
	}
	return late
}

// setGuess makes guess the types of the parameters of c, where they say more
// than the def does.
func (c *candidate) setGuess(guess []Type) {
	for i, t := range guess {
		if !betterType(t, c.params[i]) {
			guess[i] = c.params[i]
		}
	}
	if !slices.EqualFunc(guess, c.params, Type.Equal) {
		c.base, c.guess = c.params, guess
		c.setParams(guessOpen, guess)
	}
}

// betterType reports whether a parameter that had values of the type t in a
// run is better compiled for t than for the type of its def: t is a type that
// a guard tests and the def names another one or none, for what a run did
// counts more than an annotation; or t is a hint and the def gives none.
func betterType(t, def Type) bool {
	switch {
	case t.Kind == KindNever || layouts[t.Kind].arg == "":
		return false
	case t.Kind.IsAny():
		return t.Kind != KindObject && def.Kind == KindObject
	}
	return t.Kind != def.Kind
}

// setParams changes the step and the types of the parameters of c. What the
// analyses found with the other types is of no use then.
func (c *candidate) setParams(step guessStep, params []Type) {
	c.step, c.params = step, params
	c.trial = step == guessWide || step == guessLost
}

// called says that a call in code that may compile has arguments of the types
// args, one for each parameter of c.
func (a *analysis) called(c *candidate, args []Type) {
	if p := a.mod.picker; p != nil && p.running && a.solved {
		bare := make([]Type, len(args))
		for i, t := range args {
			bare[i] = t.seen().bare()
		}
		p.learn(c, bare)
		return
	}
	if p := a.mod.picker; a.quiet || p != nil && p.trial || c.step != guessOpen && c.step != guessWide {
		return // quiet: the types can still grow
	}
	for i, t := range args {
		if !passes(t, c.params[i]) && !tested(t, c.params[i]) {
			if c.other == nil {
				c.other = make([]bool, len(c.params))
			}
			c.other[i] = true
		}
	}
}

// widen gives the parameters of c that cannot take the arguments of the calls
// in compiled code (called) the types of its def, and reports whether there
// are any.
func (c *candidate) widen() bool {
	if c.other == nil {
		return false
	}
	params := slices.Clone(c.params)
	for i, other := range c.other {
		if other {
			params[i] = c.base[i]
		}
	}
	if slices.EqualFunc(params, c.params, Type.Equal) {
		return false
	}
	if c.step == guessOpen && c.open != nil {
		c.guess = c.params
	}
	for i, other := range c.other {
		if other && c.open != nil {
			c.open[i] = false
		}
	}
	c.setParams(guessWide, params)
	return true
}

// retry gives the parameters of c, which does not compile with their types,
// the other ones, and reports whether there are any.
func (c *candidate) retry() bool {
	switch c.step {
	case guessOpen:
		if c.open != nil {
			c.guess = c.params
		}
		if slices.EqualFunc(c.params, c.base, Type.Equal) {
			return false
		}
		c.setParams(guessLost, c.base)
	case guessWide:
		c.setParams(guessKept, c.guess)
	case guessLost:
		c.setParams(guessEvidence, c.guess)
	default:
		return false
	}
	c.open = nil
	return true
}

// changeGuesses changes the guesses that the judged defs show to be wrong, and
// reports whether there are any: first for the calls, whose arguments are what
// they are, then for the defs that do not compile. One that is rejected only
// for a function that it calls keeps its own: other types are of no use there.
//
// After a change, one fixed point shows whether the defs compile with the
// other types. It shows nothing else: these say less than the guesses, so what
// followed from them for the other functions would be worse than what is
// known of the program. If a def does not compile, its guesses count again.
func changeGuesses(units []*pickUnit) bool {
	trial := false
	for _, unit := range units {
		for _, c := range unit.cands {
			if !c.trial {
				continue
			}
			trial, c.trial = true, false
			if c.byCallee || c.res == nil || c.res.err != nil {
				c.retry()
			}
		}
	}
	if trial {
		return true
	}
	var wrong []*candidate
	changed := false
	for _, unit := range units {
		for _, c := range unit.cands {
			changed = c.late() || changed
			changed = c.widen() || changed
			if !c.byCallee && c.res != nil && c.res.err != nil && !c.res.construct {
				wrong = append(wrong, c)
			}
		}
	}
	if changed {
		return true
	}
	for _, c := range wrong {
		changed = c.retry() || changed
	}
	return changed
}

// guessParams chooses the types of the parameters of the candidates of units
// that the profile knows.
func guessParams(units []*pickUnit, t *types) error {
	if t == nil {
		return nil
	}
	for _, unit := range units {
		for _, c := range unit.cands {
			f := t.function(unit.file, FuncKey{c.def.qualname, c.def.firstLine()})
			if f == nil {
				continue
			}
			sigs, err := t.signatures(c, f)
			if err != nil {
				return err
			}
			if len(sigs) > 0 {
				c.setGuess(sigs[0].params)
			}
		}
	}
	return nil
}
