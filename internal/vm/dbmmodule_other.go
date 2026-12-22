//go:build !darwin

package vm

// dbm_interp_state and dbm_fini are those of the _dbm module, which only
// darwin has (dbmmodule_darwin.go).
type dbm_interp_state struct{}

func dbm_fini(ts *ThreadState) {}
