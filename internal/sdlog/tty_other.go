//go:build !linux && !darwin

package sdlog

import "os"

// isTerminal on other systems: a character device. Close enough to isatty(3)
// there (it also says yes to the null device, which only costs the prefixes).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
