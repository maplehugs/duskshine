//go:build !linux

package core

// CanControl is always true where creating virtual input needs no setup.
func CanControl() bool { return true }

func AllowControl() error { return nil }
