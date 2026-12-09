//go:build !linux

package health

import "errors"

// rebootNow is Linux only: tintype runs on a Pi; other systems build it for tests.
func rebootNow() error { return errors.ErrUnsupported }
