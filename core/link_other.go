//go:build !darwin && !windows && !linux

package core

import (
	"errors"
	"io"
)

var errUnsupported = errors.New("diagnosa link belum didukung di OS ini")

func Links() ([]LinkInfo, error)         { return nil, errUnsupported }
func FixPowerSaving(io.Writer) error     { return errUnsupported }
func RestorePowerSaving(io.Writer) error { return errUnsupported }
