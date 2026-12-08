//go:build !windows

package core

// hideDir: on Mac/Linux a leading dot already hides the name.
func hideDir(string) {}
