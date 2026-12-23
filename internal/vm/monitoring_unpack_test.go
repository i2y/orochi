package vm

import (
	"os"
	"testing"
)

// TestMonitoringUnpack: the end of a loop that unpacks its items is reported to a tool
// that the iterator has turned on.
func TestMonitoringUnpack(t *testing.T) {
	src, err := os.ReadFile("testdata/monitoring_unpack.py")
	if err != nil {
		t.Fatal(err)
	}
	wantOut, wantErr, wantStatus := runCPythonFull(t, string(src))
	gotOut, gotErr, gotStatus := runOrochi(string(src))
	if gotStatus != wantStatus || gotErr != wantErr {
		t.Errorf("exit status %d, want %d\n%s", gotStatus, wantStatus, lineDiff(gotErr, wantErr))
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
}
