//go:build !windows

package fsutil

// Hide does nothing: on Mac and Linux a leading dot already hides the name.
func Hide(string) {}
