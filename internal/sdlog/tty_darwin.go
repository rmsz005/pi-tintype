package sdlog

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal is isatty(3) (see tty_linux.go).
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}
