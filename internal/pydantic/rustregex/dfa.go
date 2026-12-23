package rustregex

import (
	"encoding/binary"
	"slices"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// dfaState is a set of states of the NFA between two characters: those that
// were reached by the character before, without what follows from them by
// empty steps, because look-arounds need the next character too.
type dfaState struct {
	next   []atomic.Pointer[dfaState] // by the kind of the next character
	nfa    []int32
	before uint8 // what look-arounds see of the character before
}

// Two states with a meaning of their own.
var (
	stateMatched = &dfaState{}
	stateDead    = &dfaState{}
)

const (
	// The states of a pattern are forgotten when they take more memory
	// than this.
	dfaBudget = 2 << 20
	// A search that makes more than this many bytes of states goes on
	// without making any, unless each served for some characters.
	searchBudget  = 2 * dfaBudget
	charsPerState = 10

	// Work between two calls of poll, about a millisecond.
	pollWork = 1 << 17
)

// dfa makes its states when a search needs them. Searches in several
// goroutines share them: transitions are read without the lock.
type dfa struct {
	prog  *prog
	mask  uint8
	start atomic.Pointer[dfaState]

	mu     sync.Mutex
	states map[string]*dfaState
	bytes  int
	step   *stepper
	key    []byte

	steppers sync.Pool // for searches that make no states
}

func newDFA(p *prog) *dfa {
	d := &dfa{prog: p, mask: p.contextMask(), step: newStepper(p)}
	d.steppers.New = func() any { return newStepper(p) }
	return d
}

// startState returns the state before the first character.
func (d *dfa) startState() *dfaState {
	if s := d.start.Load(); s != nil {
		return s
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s, _ := d.state(d.startSet(), contextEdge&d.mask)
	d.start.Store(s)
	return s
}

func (d *dfa) startSet() []int32 {
	if d.prog.anchored {
		return []int32{d.prog.start}
	}
	return nil // a stepper puts the start in for every character
}

// state finds or makes a state, with d.mu held, and returns the memory that
// it took.
func (d *dfa) state(nfa []int32, before uint8) (*dfaState, int) {
	d.key = append(d.key[:0], before)
	for _, i := range nfa {
		d.key = binary.LittleEndian.AppendUint32(d.key, uint32(i))
	}
	if s, ok := d.states[string(d.key)]; ok {
		return s, 0
	}
	n := 128 + 8*len(d.prog.after) + 8*len(nfa)
	if d.states == nil || d.bytes+n > dfaBudget {
		// Searches that are at an old state go on from there.
		d.states = map[string]*dfaState{}
		d.bytes = 0
		d.start.Store(nil)
	}
	s := &dfaState{next: make([]atomic.Pointer[dfaState], len(d.prog.after)), nfa: slices.Clone(nfa), before: before}
	d.states[string(d.key)] = s
	d.bytes += n
	return s, n
}

// transition finds the state after s and a character of a kind, and returns
// the memory that it took.
func (d *dfa) transition(s *dfaState, kind int32) (*dfaState, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t := s.next[kind].Load(); t != nil {
		return t, 0
	}
	t, n := stateMatched, 0
	if nfa, matched := d.step.next(s.nfa, s.before, kind); !matched {
		if t = stateDead; int(kind) < len(d.prog.reps) && (len(nfa) > 0 || !d.prog.anchored) {
			slices.Sort(nfa)
			t, n = d.state(nfa, d.prog.after[kind]&d.mask)
		}
	}
	s.next[kind].Store(t)
	return t, n
}

// match searches s. It calls poll, if not nil, now and then, and ends with
// its error.
func (d *dfa) match(s string, poll func() error) (bool, error) {
	p := d.prog
	st := d.startState()
	made, budget := 0, searchBudget
	nextPoll := pollWork
	for i := 0; ; {
		kind := int32(len(p.reps))
		if i < len(s) {
			if b := s[i]; b < utf8.RuneSelf {
				kind = p.ascii[b]
				i++
			} else {
				r, n := utf8.DecodeRuneInString(s[i:])
				kind = p.findKind(r)
				i += n
			}
		}
		t := st.next[kind].Load()
		if t == nil {
			var n int
			t, n = d.transition(st, kind)
			made += n
			// Making a state is work too.
			nextPoll -= n
			if made > budget {
				states := made / (128 + 8*len(p.after) + 8*len(st.nfa))
				if i < states*charsPerState && t != stateMatched && t != stateDead {
					return d.simulate(s[i:], t, poll)
				}
				budget += searchBudget
			}
		}
		if len(t.next) == 0 {
			return t == stateMatched, nil
		}
		st = t
		if i >= nextPoll {
			nextPoll = i + pollWork
			if poll != nil {
				if err := poll(); err != nil {
					return false, err
				}
			}
		}
	}
}

// simulate searches s from a state on without making states.
func (d *dfa) simulate(s string, st *dfaState, poll func() error) (bool, error) {
	p := d.prog
	step := d.steppers.Get().(*stepper)
	defer d.steppers.Put(step)
	nfa, before := slices.Clone(st.nfa), st.before
	work := 0
	for i := 0; ; {
		kind := int32(len(p.reps))
		if i < len(s) {
			r, n := utf8.DecodeRuneInString(s[i:])
			kind = p.findKind(r)
			i += n
		}
		next, matched := step.next(nfa, before, kind)
		if matched {
			return true, nil
		}
		if int(kind) == len(p.reps) || len(next) == 0 && p.anchored {
			return false, nil
		}
		nfa = append(nfa[:0], next...)
		before = p.after[kind] & d.mask
		if work += 16 + 8*step.visited; work >= pollWork {
			work = 0
			if poll != nil {
				if err := poll(); err != nil {
					return false, err
				}
			}
		}
	}
}

// stepper makes steps of the NFA. The marks are the number of the step in
// which something was seen.
type stepper struct {
	prog    *prog
	now     uint32
	visited int
	seen    []uint32 // instructions that empty steps reached
	added   []uint32 // instructions in out
	tested  []uint32 // sets that were looked at, and the answers
	has     []bool
	stack   []int32
	out     []int32
}

func newStepper(p *prog) *stepper {
	return &stepper{prog: p, seen: make([]uint32, len(p.insts)), added: make([]uint32, len(p.insts)),
		tested: make([]uint32, len(p.sets)), has: make([]bool, len(p.sets))}
}

// next takes the states nfa over a character of a kind. The result is valid
// until the next call. matched means that there is a match before the
// character.
func (x *stepper) next(nfa []int32, before uint8, kind int32) (out []int32, matched bool) {
	p := x.prog
	if x.now++; x.now == 0 {
		clear(x.seen)
		clear(x.added)
		clear(x.tested)
		x.now = 1
	}
	now := x.now
	x.visited = 0
	x.out = x.out[:0]
	var looks lookSet
	if p.looks != 0 {
		looks = satisfied(before, p.after[kind])
	}
	atEnd := int(kind) == len(p.reps)
	stack := x.stack[:0]
	push := func(i int32) {
		if x.seen[i] != now {
			x.seen[i] = now
			stack = append(stack, i)
		}
	}
	defer func() { x.stack = stack }()
	for k := -1; k < len(nfa); k++ {
		if k >= 0 {
			push(nfa[k])
		} else if !p.anchored {
			push(p.start)
		}
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x.visited++
			switch in := &p.insts[i]; in.op {
			case instMatch:
				return nil, true
			case instSplit:
				push(in.out)
				push(in.out1)
			case instLook:
				if looks.contains(lookKind(in.arg)) {
					push(in.out)
				}
			case instRune:
				if atEnd || x.added[in.out] == now {
					continue
				}
				if x.tested[in.arg] != now {
					x.tested[in.arg] = now
					x.has[in.arg] = rangesContain(p.sets[in.arg], p.reps[kind])
				}
				if x.has[in.arg] {
					x.added[in.out] = now
					x.out = append(x.out, in.out)
				}
			}
		}
	}
	return x.out, false
}
