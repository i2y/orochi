package coremath

import (
	"runtime"
	"testing"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func TestFenv(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	fpstatus.ClearFloatstatus()
	defer fpstatus.ClearFloatstatus()
	check := func(what string, want int) {
		t.Helper()
		if got := fetestexcept(FE_ALL_EXCEPT); got != want {
			t.Errorf("%s: flags %d, want %d", what, got, want)
		}
	}
	fpstatus.SetFloatstatusOverflow()
	fpstatus.SetFloatstatusInvalid()
	check("set", FE_OVERFLOW|FE_INVALID)
	if got := fetestexcept(FE_OVERFLOW | FE_UNDERFLOW); got != FE_OVERFLOW {
		t.Errorf("fetestexcept: %d", got)
	}
	feclearexcept(FE_INVALID | FE_UNDERFLOW)
	check("feclearexcept", FE_OVERFLOW)

	// feholdexcept saves and clears; feupdateenv keeps what was raised since
	env := feholdexcept()
	check("feholdexcept", 0)
	fpstatus.SetFloatstatusDivbyzero()
	feupdateenv(env)
	check("feupdateenv", FE_OVERFLOW|FE_DIVBYZERO)

	// fegetexceptflag and fesetexceptflag touch only the flags of excepts
	flag := fegetexceptflag(FE_OVERFLOW | FE_UNDERFLOW)
	if flag != FE_OVERFLOW {
		t.Errorf("fegetexceptflag: %d", flag)
	}
	fpstatus.SetFloatstatusUnderflow()
	fesetexceptflag(flag, FE_UNDERFLOW) // underflow was not set in flag
	check("fesetexceptflag clear", FE_OVERFLOW|FE_DIVBYZERO)
	fesetexceptflag(FE_UNDERFLOW, FE_UNDERFLOW|FE_OVERFLOW) // overflow is not set in flag
	check("fesetexceptflag set and clear", FE_DIVBYZERO|FE_UNDERFLOW)

	// the flags of the operations are seen after fenvPass
	feclearexcept(FE_ALL_EXCEPT)
	z := volatile64(0x1p-1022)
	z = fenvPass(float64(z * z))
	if fetestexcept(FE_ALL_EXCEPT) != FE_UNDERFLOW {
		t.Errorf("z*z: flags %d", fetestexcept(FE_ALL_EXCEPT))
	}
	fenvSink = z
}
