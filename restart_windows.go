//go:build windows

package main

import "errors"

func reexecSelf(_ string) error {
	return errors.New("in-place self-restart is not supported on Windows")
}
