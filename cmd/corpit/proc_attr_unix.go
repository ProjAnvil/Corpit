//go:build !windows

package main

import "syscall"

// procSysAttr returns a *syscall.SysProcAttr configured for launching the
// re-executed child process as a detached background daemon on POSIX systems.
//
// Setsid instructs the kernel to create a new session and process group for
// the child, detaching it from any controlling terminal. This is the standard
// POSIX daemonization step that prevents the background server from receiving
// SIGINT/SIGHUP delivered to the original terminal's foreground process group.
func procSysAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
