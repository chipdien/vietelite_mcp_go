//go:build !windows

package main

import (
	"os"
	"strings"
	"syscall"
)

// reexecSelf replaces the current process image with the (possibly updated)
// executable on disk while preserving PID, CLI arguments, and environment.
func reexecSelf(initialExe string) error {
	target := initialExe
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		target = strings.TrimSuffix(exe, " (deleted)")
	}
	return syscall.Exec(target, os.Args, os.Environ())
}
