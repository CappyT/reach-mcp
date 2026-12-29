//go:build unix

package main

import "syscall"

// ownerOnlyFiles makes every file that this process creates private to its
// user.
func ownerOnlyFiles() { syscall.Umask(0o077) }
