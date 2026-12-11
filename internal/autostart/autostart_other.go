//go:build !windows

package autostart

import "errors"

const Arg = "--autostart"

var errUnsupported = errors.New("démarrage automatique disponible uniquement sous Windows")

func Enabled() (bool, error) { return false, errUnsupported }
func Set(bool) error         { return errUnsupported }
func Migrate() error         { return nil }
