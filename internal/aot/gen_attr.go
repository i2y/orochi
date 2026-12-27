package aot

import (
	"bytes"
	"fmt"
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
// for the instructions after the one that asked, until the next label. The
// generator keeps which view it holds of the value in which register, and
// adds what an instruction wants to know to the site that made the view.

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

// objectView is a view that the code holds.
type objectView struct {
	site  *siteGen
	n     int  // of its variables
	loads bool // the code has the values of the attributes
}

// view and values are the variables of the view and of the values of the
// object's attributes.
func (v *objectView) view() string   { return "vw" + strconv.Itoa(v.n) }
func (v *objectView) values() string { return "vs" + strconv.Itoa(v.n) }

// objectViews are the views that the code holds before an instruction.
type objectViews struct {
	// value numbers the values of the registers: two registers with one
	// number hold the same object.
	value map[int]int
	next  int
	// views are the views of the values, by their numbers.
	views map[int]*objectView
	count int // of the views that the function has
}

// valueOf returns the number of the value in register r.
func (vs *objectViews) valueOf(r int) int {
	n, ok := vs.value[r]
	if !ok {
		vs.next++
		n = vs.next
		if vs.value == nil {
			vs.value = map[int]int{}
		}
		vs.value[r] = n
	}
	return n
}

// dropViews forgets the views: other code may have run, or the instruction can
// be reached from elsewhere.
func (fg *funcGen) dropViews() {
	clear(fg.objects.value)
	clear(fg.objects.views)
}

// keepViews updates what the code holds after the instruction pc.
func (fg *funcGen) keepViews(pc int) {
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	if info.Class != opTyped || info.Flushes || info.Call != nil || slices.ContainsFunc(info.Stops, StopKind.After) {
		fg.dropViews()
		return
	}
	if in.Op == bytecode.OpMove {
		n := fg.objects.valueOf(int(in.B))
		fg.objects.value[int(in.A)] = n
		return
	}
	_, writes := bytecode.RegEffects(fg.co, in)
	for _, r := range writes {
		delete(fg.objects.value, int(r))
	}
}

// member writes the code that gets a view of the object in register r where
// the code holds none, and returns the view and the index of the member that
// is the Go expression expr.
func (fg *funcGen) member(pc, r int, expr string) (v *objectView, k int) {
	vs := &fg.objects
	n := vs.valueOf(r)
	if v = vs.views[n]; v != nil {
		if k, ok := v.site.member(expr); ok {
			return v, k
		}
	}
	v = &objectView{site: fg.g.newSite(fg.gf), n: vs.count}
	vs.count++
	if vs.views == nil {
		vs.views = map[int]*objectView{}
	}
	vs.views[n] = v
	k, _ = v.site.member(expr)
	view, obj := fg.use(v.view(), "*aotrt.View"), fg.box(pc, r)
	fg.line("if %s = aotrt.ViewHit(%s, &%s, %s); %s == nil {", view, fg.use("views", "[]aotrt.View"), v.site.name, obj, view)
	fg.findView(v, obj)
	fg.line("}")
	return v, k
}

// attribute is member for a member that loads or stores an attribute: the code
// has the values of the attributes too.
func (fg *funcGen) attribute(pc, r int, expr string) (v *objectView, k int) {
	v, k = fg.member(pc, r, expr)
	if !v.loads {
		v.loads = true
		fg.line("%s = %s.Values(%s)", fg.use(v.values(), "[]aotrt.Value"), v.view(), fg.box(pc, r))
	}
	return v, k
}

// findView writes the code that looks for the view v of obj.
func (fg *funcGen) findView(v *objectView, obj string) {
	fg.line("%s = aotrt.FindView(ts, &%s, %s)", v.view(), v.site.name, obj)
}

// findViews writes the code that gets the views again that the code holds
// before the instruction pc, after it added an attribute to an object. The
// code goes on without those of objects that no live register holds.
func (fg *funcGen) findViews(pc int) {
	vs := &fg.objects
	live := fg.liveTemps(pc + 1)
	var numbers []int
	for n := range vs.views {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	for _, n := range numbers {
		at := -1
		for r, m := range vs.value {
			if m == n && (r < fg.nloc || slices.Contains(live, r)) && (at < 0 || r < at) {
				at = r
			}
		}
		if at < 0 {
			delete(vs.views, n)
			continue
		}
		v, obj := vs.views[n], fg.box(pc, at)
		fg.findView(v, obj)
		if v.loads {
			fg.line("%s = %s.Values(%s)", v.values(), v.view(), obj)
		}
	}
}

func emitObjectLoad(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		fg.stopNow(StopAttr, pc)
		return nil
	}
	t := info.Writes[0].Type
	v, k := fg.attribute(pc, int(in.B), fmt.Sprintf("{Kind: aotrt.MemberLoad, Name: %q}", fg.co.Names[in.C]))
	x := fg.temp("aotrt.Value")
	fg.line("if %s = %s.Load(%s, %d); %s.IsNULL() {", x, v.view(), v.values(), k, x)
	fg.line("%s, %s = aotrt.LoadMember(ts, &%s, %s, %d, %s)", x, fg.scratch("ok"), v.site.name, v.view(), k, fg.box(pc, int(in.B)))
	fg.stopIf(StopAttr, "!ok", pc)
	fg.line("}")
	fg.assign(int(in.A), t.Kind, fg.unbox(StopAttrType, pc, t, x))
	return nil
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
	fg.stopIf(StopAttr, fmt.Sprintf("!aotrt.StoreMember(ts, &%s, %s, %d, %s, %s)", v.site.name, v.view(), k, fg.box(pc, A), x), pc)
	if d := fg.gf.fn.Name; d == "__init__" || d == "__new__" {
		// The store adds an attribute, as a rule: the code asks again
		// where it needs a view.
		fg.dropViews()
	} else {
		fg.findViews(pc)
	}
	fg.line("}")
	return nil
}

// viewsLine is the start of a function whose code has sites.
func (fg *funcGen) viewsLine(w *bytes.Buffer) {
	if fg.vars["views"] != "" {
		w.WriteString("views = ts.AOTViews()\n")
	}
}
