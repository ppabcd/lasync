//go:build !darwin && !windows && !linux

package netlink

import (
	"errors"
	"io"
)

var errUnsupported = errors.New("link diagnostics are not supported on this OS yet")

func Links() ([]LinkInfo, error)         { return nil, errUnsupported }
func FixPowerSaving(io.Writer) error     { return errUnsupported }
func RestorePowerSaving(io.Writer) error { return errUnsupported }
