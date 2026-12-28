package aot

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the emitters of the attributes of objects (infer_attr.go).
//
// The Go asks an object once for all its attributes (aotrt.Site): the view
// that it gets says where the attributes of the object are, and is true until
// Python code runs or an attribute is added to an object. So a view is good
// for the instructions after the one that asked (gen_held.go). The generator
// adds what these want to know to the site that made the view.

// siteGen is an aotrt.Site of the generated code.
type siteGen struct {
	name    string
	members []string // the Go of each member
}

// maxSiteMembers is the most members that aotrt.RegisterSite takes.
const maxSiteMembers = 16

// newSite returns a new site for the code of gf.
func (g *generator) newSite(gf *genFunc) *siteGen {
	s := &siteGen{name: fmt.Sprintf("aotSite_%s_%d", gf.id, gf.nsites)}
	gf.nsites++
	g.sites = append(g.sites, s)
	return s
}

// member returns the index of the member of the site that is the Go
// expression expr, which it adds when it is not there. ok is false when the
// site is full.
func (s *siteGen) member(expr string) (k int, ok bool) {
	if k = slices.Index(s.members, expr); k >= 0 {
		return k, true
	}
	if len(s.members) == maxSiteMembers {
		return 0, false
	}
	s.members = append(s.members, expr)
	return len(s.members) - 1, true
}

// writeSites writes the declarations of the sites and their registration.
func (g *generator) writeSites() {
	if len(g.sites) == 0 {
		return
	}
	g.decls.WriteString("// The objects whose attributes the compiled code looks at, a site for each\n// place that asks.\nvar (\n")
	for _, s := range g.sites {
		fmt.Fprintf(&g.decls, "%s = aotrt.Site{Members: []aotrt.SiteMember{\n%s,\n}}\n", s.name, strings.Join(s.members, ",\n"))
		fmt.Fprintf(&g.inits, "aotrt.RegisterSite(&%s)\n", s.name)
	}
	g.decls.WriteString(")\n\n")
}

// objectView is a view that the code has of the object in a register.
type objectView struct {
	site *siteGen
	reg  int
}

// view and values are the variables of the view and of the values of the
// object's attributes.
func (v objectView) view() string   { return "vw" + strconv.Itoa(v.reg) }
func (v objectView) values() string { return "vs" + strconv.Itoa(v.reg) }

// dropViews forgets the views: other code may have run.
func (fg *funcGen) dropViews() { fg.objects = nil }

// member writes the code that gets a view of the object in register r where
// the code has none, and returns the view and the index of the member that
// is the Go expression expr.
func (fg *funcGen) member(pc, r int, expr string) (v objectView, k int) {
	h, held := fg.objects[r]
	if h.key != "" {
		if k, ok := h.site.member(expr); ok {
			return objectView{h.site, r}, k
		}
	}
	key := fg.siteKey(pc, r)
	site, ok := fg.viewSites[key], false
	if site != nil {
		k, ok = site.member(expr)
	}
	if !ok {
		site = fg.g.newSite(fg.gf)
		fg.viewSites[key] = site
		k, _ = site.member(expr)
	}
	if !held {
		h.from = noAttr
	}
	h.heldView, h.attrs = heldView{key: key, site: site}, nil
	fg.askView(itself(r), site, fg.box(pc, r))
	fg.objects = fg.objects.set(r, h)
	if h.from.reg >= 0 {
		fg.copyView(h.from, itself(r), h.heldView)
	}
	return objectView{site, r}, k
}

// attribute is member for a member that loads or stores an attribute: the code
// has the values of the attributes too.
func (fg *funcGen) attribute(pc, r int, expr string) (v objectView, k int) {
	v, k = fg.member(pc, r, expr)
	if h := fg.objects[r]; !h.loads {
		h.loads = true
		fg.takeValues(itself(r), fg.box(pc, r))
		fg.objects = fg.objects.set(r, h)
		if h.from.reg >= 0 {
			fg.copyView(h.from, itself(r), h.heldView)
		}
	}
	return v, k
}

// findViews writes the code that gets the views again that the code has
// before the instruction pc, after it added an attribute to an object. The
// code goes on without those that it does not need.
func (fg *funcGen) findViews(pc int) {
	held := heldObjects{}
	for r, h := range fg.objects {
		if fg.needsView(pc+1, r) {
			held[r] = h
		}
	}
	fg.objects = inBoth(held, held)
	for _, r := range slices.Sorted(maps.Keys(fg.objects)) {
		h := fg.objects[r]
		if h.key == "" {
			continue
		}
		fg.findView(itself(r), h.heldView, fg.box(pc, r))
		for _, name := range slices.Sorted(maps.Keys(h.attrs)) {
			if a, x := (attrOf{r, name}), h.attrs[name]; x.key != "" {
				fg.findView(a, x.heldView, fg.attrVar(a, x.kind))
			}
		}
	}
}

func emitObjectLoad(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		fg.stopNow(StopAttr, pc)
		return nil
	}
	A, t, a := int(in.A), info.Writes[0].Type, attrOf{int(in.B), in.C}
	held := fg.objects[a.reg].attrs[a.name]
	if fits(held.kind, t.Kind) {
		x := fg.attrVar(a, held.kind)
		if held.kind != t.Kind {
			x = fmt.Sprintf(layouts[held.kind].box, x)
		}
		fg.assign(A, t.Kind, x)
	} else {
		v, _ := fg.attribute(pc, a.reg, loadMember(fg.co.Names[a.name]))
		x := fg.loadAttr(a, v.site, fg.box(pc, a.reg), func(kind StopKind, cond string) { fg.stopIf(kind, cond, pc) })
		x = fg.unbox(StopAttrType, pc, t, x)
		if held = fg.objectsAfter(pc, fg.objects)[a.reg].attrs[a.name]; held.kind != KindNever && A != a.reg {
			fg.line("%s = %s", fg.attrVar(a, held.kind), x)
		}
		fg.assign(A, t.Kind, x)
	}
	if h, ok := fg.objectsAfter(pc, fg.objects)[A]; ok {
		fg.copyView(itself(A), a, h.heldView)
	}
	return nil
}

// loadMember is the Go of the member that loads the attribute name.
func loadMember(name string) string {
	return fmt.Sprintf("{Kind: aotrt.MemberLoad, Name: %q}", name)
}

func emitObjectStore(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		fg.stopNow(StopAttr, pc)
		return nil
	}
	if run := fg.fieldRuns[pc]; run != nil {
		return fg.storeInRun(run, pc, in)
	}
	A := int(in.A)
	v, k := fg.attribute(pc, A, fmt.Sprintf("{Kind: aotrt.MemberStore, Name: %q}", fg.co.Names[in.B]))
	x := fg.temp("aotrt.Value")
	fg.line("%s = %s", x, fg.box(pc, int(in.C)))
	fg.line("if !%s.Store(%s, %d, %s) {", v.view(), v.values(), k, x)
	unmade := ""
	if u := fg.unmadeIn(pc, A); u != nil {
		unmade = u.plan + " != nil"
	}
	fg.stopIf(StopAttr, anyOf(unmade, fmt.Sprintf("!aotrt.StoreMember(ts, &%s, %s, %d, %s, %s)", v.site.name, v.view(), k, fg.box(pc, A), x)), pc)
	if fg.makesObject() {
		// The store adds an attribute, as a rule: the code asks again
		// where it needs a view.
		fg.line("}")
		return nil
	}
	fg.findViews(pc)
	if fg.inlined != nil {
		fg.body.WriteString(addedHere)
	}
	fg.line("}")
	a := attrOf{A, in.B}
	if x := fg.objectsAfter(pc, fg.objects)[A].attrs[a.name]; x.kind != KindNever {
		fg.line("%s = %s", fg.attrVar(a, x.kind), fg.data(pc, int(in.C)))
		fg.copyView(a, itself(int(in.C)), x.heldView)
	}
	return nil
}

// viewsLine is the start of a function whose code has sites.
func (fg *funcGen) viewsLine(w *bytes.Buffer) {
	if fg.vars["views"] != "" {
		w.WriteString("views = ts.AOTViews()\n")
	}
}
