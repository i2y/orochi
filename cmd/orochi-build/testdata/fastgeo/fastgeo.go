// Package fastgeo is an extension module of the tests of orochi-build.
package fastgeo

import "github.com/i2y/orochi"

type point struct{ x, y int64 }

var pointClass = orochi.NewClass(orochi.ClassDef[*point]{
	Name:  "Point",
	Owned: true,
	New: func(t *orochi.Thread, args orochi.Args) (*point, error) {
		p := &point{}
		return p, args.Unpack("Point", &p.x, &p.y)
	},
	Attrs: map[string]orochi.Attr[*point]{
		"x": {Get: func(t *orochi.Thread, p *point) (orochi.Object, error) { return t.NewInt(p.x), nil }},
		"y": {Get: func(t *orochi.Thread, p *point) (orochi.Object, error) { return t.NewInt(p.y), nil }},
	},
})

// Module is the Python module fastgeo.
var Module = orochi.NewModule("fastgeo", orochi.Members{
	"Point": pointClass,
	"area":  orochi.FuncOf("area", func(w, h int64) int64 { return w * h }),
})
