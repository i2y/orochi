//go:build !orochi_nossl

package vm

import (
	"cmp"
	"slices"
	"testing"
)

// TestSSLObjectIndexes compares the sorted tables of the names and OIDs with
// sslOIDByNID, and each lookup in them with a search from the lowest NID on.
func TestSSLObjectIndexes(t *testing.T) {
	var byOID, byName []uint16
	oids, names := map[string]int{}, map[string]int{}
	first := func(m map[string]int, key string, nid int) {
		if _, ok := m[key]; !ok {
			m[key] = nid
		}
	}
	for nid := range sslOIDByNID {
		info, ok := sslNID2Info(nid)
		if !ok {
			continue
		}
		if info.hasOID {
			byOID = append(byOID, uint16(nid))
			first(oids, info.oid, nid)
		}
		byName = append(byName, uint16(2*nid), uint16(2*nid+1))
		first(names, info.shortName, nid)
		first(names, info.longName, nid)
	}
	slices.SortFunc(byOID, func(a, b uint16) int {
		return cmp.Or(cmp.Compare(sslOIDByNID[a].oid, sslOIDByNID[b].oid), cmp.Compare(a, b))
	})
	slices.SortFunc(byName, func(a, b uint16) int {
		return cmp.Or(cmp.Compare(sslObjectName(a), sslObjectName(b)), cmp.Compare(a, b))
	})
	if !slices.Equal(byOID, sslNIDsByOID[:]) {
		t.Errorf("sslNIDsByOID is not up to date, want %d", byOID)
	}
	if !slices.Equal(byName, sslNIDsByName[:]) {
		t.Errorf("sslNIDsByName is not up to date, want %d", byName)
	}
	for oid, nid := range oids {
		if info, ok := sslOID2Info(oid); !ok || info.nid != nid {
			t.Errorf("sslOID2Info(%q) = %v, %v, want the NID %d", oid, info, ok, nid)
		}
	}
	for name, nid := range names {
		if info, ok := sslName2Info(name); !ok || info.nid != nid {
			t.Errorf("sslName2Info(%q) = %v, %v, want the NID %d", name, info, ok, nid)
		}
	}
	for _, no := range []string{"", "1", "1.2.3", "2.5.29.430", "zz", "~", "RSAdsi"} {
		if info, ok := sslOID2Info(no); ok {
			t.Errorf("sslOID2Info(%q) = %v", no, info)
		}
		if info, ok := sslName2Info(no); ok {
			t.Errorf("sslName2Info(%q) = %v", no, info)
		}
	}
}
