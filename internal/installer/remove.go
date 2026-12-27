package installer

import (
	"fmt"
	"sort"
	"strings"
)

// RemovedDist is a distribution that RemoveOthers removed.
type RemovedDist struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// RemoveResult is the outcome of RemoveOthers.
type RemoveResult struct {
	Removed  []RemovedDist `json:"removed"`
	Warnings []string      `json:"warnings"`
	Error    string        `json:"error,omitempty"`
}

// RemoveOthers removes the distributions of the scheme's library
// directories whose names are not in keep: the files that their RECORDs
// name, inside the prefix, but for those that the RECORD of a distribution
// that stays names too (a package that was split or renamed: the new one
// has been installed over the files of the old one). One without a RECORD
// stays, with a warning. With dryRun nothing changes. It needs no GIL.
func RemoveOthers(req *Request, keep []string, dryRun bool) (res RemoveResult) {
	if req.Prefix == "" {
		return RemoveResult{Error: "packages are removed from a virtual environment only"}
	}
	stays := map[string]bool{}
	for _, n := range keep {
		stays[canonicalizeName(n)] = true
	}
	all, err := findInstalledIf([]string{req.Scheme.Purelib, req.Scheme.Platlib}, func(string) bool { return true })
	if err != nil {
		return RemoveResult{Error: err.Error()}
	}
	var others []InstalledDist
	for name, d := range all {
		if !stays[name] {
			others = append(others, d)
		}
	}
	if len(others) == 0 {
		return res
	}
	sort.Slice(others, func(i, j int) bool { return others[i].Name < others[j].Name })
	// Without regard to case, as file systems have it that take two names
	// that differ in case for the same file.
	used := map[string]bool{}
	for name, d := range all {
		if stays[name] {
			paths, _ := req.recordPaths(d, req.Scheme.Scripts, req.Prefix)
			for _, p := range paths {
				used[strings.ToLower(p)] = true
			}
		}
	}
	for _, d := range others {
		files, err := req.recordPaths(d, req.Scheme.Scripts, req.Prefix)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("not removed: %v", err))
			continue
		}
		if !dryRun {
			own := files[:0]
			for _, p := range files {
				if !used[strings.ToLower(p)] {
					own = append(own, p)
				}
			}
			if err := removePaths(compact(compressForRename(own, req.schemeDirs()))); err != nil {
				res.Error = fmt.Sprintf("removing %s %s: %v", d.Name, d.Version, err)
				return res
			}
		}
		res.Removed = append(res.Removed, RemovedDist{d.Name, d.Version})
	}
	return res
}

// removePaths removes all of paths, or none when one cannot be moved aside.
func removePaths(paths []string) error {
	var t transaction
	for _, p := range paths {
		if err := t.stash(p); err != nil {
			t.rollback()
			return err
		}
	}
	return t.commit()
}
