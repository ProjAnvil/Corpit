//go:build windows

package main

import "syscall"

// procSysAttr returns a *syscall.SysProcAttr for launching the re-executed
// child process as a detached background process on Windows.
//
// The POSIX-only Setsid field is not present in syscall.SysProcAttr on
// Windows, so a zero-value struct is returned. Background detachment on
// Windows is achieved purely through os.StartProcess with redirected stdio
// handles (see daemonize); there is no controlling-terminal concept that
// requires an equivalent of setsid.
func procSysAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{}
}
