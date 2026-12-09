package sdlog

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal is isatty(3): true only for a terminal (not /dev/null, a pipe
// or the journal's socket).
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
