//go:build windows

package main

import "testing"

// TestProcSysAttr_Windows_NonNil ensures the Windows stub returns a usable
// zero-value *syscall.SysProcAttr. Setsid is not available on Windows; the
// background detachment is provided by os.StartProcess with redirected stdio.
func TestProcSysAttr_Windows_NonNil(t *testing.T) {
	attr := procSysAttr()
	if attr == nil {
		t.Fatal("procSysAttr returned nil on Windows")
	}
}
