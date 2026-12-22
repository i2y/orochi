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
// It only grows, so that the fixed point of analyzePickUnits ends.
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

// setParams changes the step and the types of the parameters of c, and forgets
// what the analysis with the other types found.
func (c *candidate) setParams(step guessStep, params []Type) {
	c.step, c.params = step, params
	c.ret, c.res = Type{}, nil
	c.starts++
}

// widen gives the parameters of c that cannot take the arguments of a call in
// compiled code, of the types args, the types of its def, and reports whether
// it did.
func (c *candidate) widen(args []Type) bool {
	if c.step != guessOpen && c.step != guessWide || c.rejected || len(args) != len(c.params) {
		return false
	}
	params := slices.Clone(c.params)
	for i, t := range args {
		if !passes(t, params[i]) {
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
