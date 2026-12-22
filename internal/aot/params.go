package aot

import "slices"

// This file chooses the types of the parameters that no annotation gives.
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
)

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
}

// called says that a call in code that may compile has arguments of the types
// args, one for each parameter of c.
func (a *analysis) called(c *candidate, args []Type) {
	if a.quiet || c.step != guessOpen && c.step != guessWide {
		return // quiet: the types can still grow
	}
	for i, t := range args {
		if !passes(t, c.params[i]) {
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
	c.setParams(guessWide, params)
	return true
}

// retry gives the parameters of c, which does not compile with their types,
// the other ones, and reports whether there are any.
func (c *candidate) retry() bool {
	switch c.step {
	case guessOpen:
		c.setParams(guessLost, c.base)
	case guessWide:
		c.setParams(guessKept, c.guess)
	default:
		return false
	}
	return true
}

// changeGuesses changes the guesses that the judged defs show to be wrong, and
// reports whether there are any: first for the calls, whose arguments are what
// they are, then for the defs that do not compile. One that is rejected only
// for a function that it calls waits until that has no other types to try.
func changeGuesses(units []*pickUnit) bool {
	var wrong, byCallee []*candidate
	changed := false
	for _, unit := range units {
		for _, c := range unit.cands {
			changed = c.widen() || changed
			switch {
			case c.byCallee:
				byCallee = append(byCallee, c)
			case c.res != nil && c.res.err != nil && !c.res.construct:
				wrong = append(wrong, c)
			}
		}
	}
	for _, list := range [][]*candidate{wrong, byCallee} {
		if changed {
			return true
		}
		for _, c := range list {
			changed = c.retry() || changed
		}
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
