package aot

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the stores of the attributes that an __init__ gives its object
// (aotrt.Fields).
//
// Each store of a new attribute gives the object another shape, for which the
// code would have to look at the object again. In a run of stores between which
// nothing can see the object, the code writes the values to their places, and
// the object gets its shape once, after the last. A stop in the run gives it the
// attributes that it has got until there.

// fieldRun is a run of stores of attributes of the first argument.
type fieldRun struct {
	site *siteGen
	n    int   // of its variables
	pcs  []int // the stores
}

func (run *fieldRun) values() string { return "iv" + strconv.Itoa(run.n) }
func (run *fieldRun) shape() string  { return "sh" + strconv.Itoa(run.n) }

// findRuns finds the runs of stores of an __init__ without a frame. One of a
// class with __slots__ has none: the slots of an object are there from the start.
func (fg *funcGen) findRuns() {
	fn := fg.fn
	if fg.framed() || fn.Name != "__init__" || len(fn.Params) == 0 || fg.co.LocalsPlusKinds[0]&(coFastCell|coFastFree) != 0 {
		return
	}
	if c := fn.Params[0].class; c != nil && c.slotted() {
		return
	}
	for pc := range fg.co.Instrs {
		if _, writes := bytecode.RegEffects(fg.co, fg.co.Instrs[pc]); fg.reach[pc] && slices.Contains(writes, 0) {
			return // the register has another object at times
		}
	}
	var run *fieldRun
	names := map[string]bool{}
	end := func() {
		if run != nil {
			if fg.fieldRuns == nil {
				fg.fieldRuns = map[int]*fieldRun{}
			}
			run.n = fg.nruns
			fg.nruns++
			for _, pc := range run.pcs {
				fg.fieldRuns[pc] = run
			}
		}
		run = nil
		clear(names)
	}
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] || fg.labels[pc] {
			end()
			if !fg.reach[pc] {
				continue
			}
		}
		info := &fn.Instrs[pc].info
		if info.Class != opTyped || info.Flushes || info.Call != nil || info.NoNext || slices.ContainsFunc(info.Stops, StopKind.After) || !slices.Equal(fg.succs[pc], []int{pc + 1}) {
			end()
			continue
		}
		switch in.Op {
		case bytecode.OpStoreAttr:
			name := fg.co.Names[in.B]
			if in.A != 0 || in.C == 0 {
				end() // of another object, which can be the same one, or the object goes elsewhere
				continue
			}
			if names[name] || run != nil && len(run.pcs) == maxSiteMembers {
				end()
			}
			if run == nil {
				run = &fieldRun{}
			}
			names[name] = true
			run.pcs = append(run.pcs, pc)
			continue
		case bytecode.OpLoadAttr, bytecode.OpLoadMethod:
			if names[fg.co.Names[in.C]] {
				end() // the other object can be the same one
			}
		}
		if reads, _ := bytecode.RegEffects(fg.co, in); slices.Contains(reads, 0) {
			end()
		}
	}
	end()
}

// storeInRun writes the store in at pc of the run.
func (fg *funcGen) storeInRun(run *fieldRun, pc int, in bytecode.Instr) error {
	k, obj := slices.Index(run.pcs, pc), fg.box(pc, 0)
	values, shape := fg.use(run.values(), fmt.Sprintf("*[%d]aotrt.Value", len(run.pcs))), fg.use(run.shape(), "*aotrt.Shape")
	if fg.inlined != nil {
		return fg.fieldInPlace(run, k, pc, in)
	}
	if k == 0 {
		run.site = fg.runSite(run)
		fg.line("%s, %s = aotrt.Fields[[%d]aotrt.Value](ts, &%s, %s)", values, shape, len(run.pcs), run.site.name, obj)
	}
	x := fg.temp("aotrt.Value")
	fg.line("%s = %s", x, fg.box(pc, int(in.C)))
	fg.forcedStop(StopAttr, pc)
	fg.line("if %s != nil {\n%s[%d] = %s\n} else {", shape, values, k, x)
	fg.stopWhere(StopAttr, fmt.Sprintf("!aotrt.StoreField(ts, &%s, %d, %s, %s)", run.site.name, k, obj, x), pc)
	fg.line("}")
	if k == len(run.pcs)-1 {
		fg.line("if %s != nil {\naotrt.FieldsDone(%s, %s, 0)\n} else {\naotrt.FieldsLearn(ts, &%s, %s)\n}", shape, obj, shape, run.site.name, obj)
		fg.dropViews()
	}
	return nil
}

// runSite returns the site of the run: the same one for the function and where
// the function is in place of a call.
func (fg *funcGen) runSite(run *fieldRun) *siteGen {
	key := runKey{fg.gf, run.n}
	site := fg.g.runSites[key]
	if site == nil {
		site = fg.g.newSite(fg.gf)
		for _, at := range run.pcs {
			site.member(fmt.Sprintf("{Kind: aotrt.MemberStore, Name: %q}", fg.co.Names[fg.co.Instrs[at].B]))
		}
		if fg.g.runSites == nil {
			fg.g.runSites = map[runKey]*siteGen{}
		}
		fg.g.runSites[key] = site
	}
	return site
}

type runKey struct {
	gf *genFunc
	n  int
}

// fieldInPlace writes the store k of the run of an __init__ in place, whose
// object has the attribute already (aotrt.NewFields).
func (fg *funcGen) fieldInPlace(run *fieldRun, k, pc int, in bytecode.Instr) error {
	fg.forcedStop(StopAttr, pc)
	fg.line("%s[%d] = %s", fg.use(run.values(), fmt.Sprintf("*[%d]aotrt.Value", len(run.pcs))), k, fg.box(pc, int(in.C)))
	return nil
}

// fieldsAt returns the code that gives the object the attributes that a run of
// stores has written before the instruction pc, for a stop there.
func (fg *funcGen) fieldsAt(pc int) string {
	for at, run := range fg.fieldRuns {
		if at != run.pcs[0] || pc <= at || pc > run.pcs[len(run.pcs)-1] {
			continue
		}
		left := 0
		for _, store := range run.pcs {
			if store >= pc {
				left++
			}
		}
		return fmt.Sprintf("if %s != nil {\naotrt.FieldsDone(%s, %s, %d)\n}\n", run.shape(), fg.box(pc, 0), run.shape(), left)
	}
	return ""
}
