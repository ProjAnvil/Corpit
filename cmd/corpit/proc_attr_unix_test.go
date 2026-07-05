//go:build !windows

package main

import (
	"testing"

	"syscall"
)

// TestProcSysAttr_POSIX_Setsid ensures the POSIX helper configures Setsid so
// the daemonized child detaches from the controlling terminal. Regression
// guard for the Windows cross-compile fix: if anyone removes the helper or
// the Setsid line, this test fails on linux/darwin.
func TestProcSysAttr_POSIX_Setsid(t *testing.T) {
	attr := procSysAttr()
	if attr == nil {
		t.Fatal("procSysAttr returned nil on POSIX platform")
	}
	if !attr.Setsid {
		t.Errorf("procSysAttr().Setsid = false on POSIX platform, want true (daemon must detach from controlling terminal)")
	}
	// Sanity check: the helper must return a fresh value each call so the
	// caller can never mutate shared state across daemonize invocations.
	other := procSysAttr()
	if attr == other {
		t.Error("procSysAttr returned the same pointer across calls; expected a fresh struct per invocation")
	}
	// Ensure the returned type matches what os.ProcAttr.Sys expects — guards
	// against accidental type drift if the helper signature changes.
	var _ *syscall.SysProcAttr = attr
}
