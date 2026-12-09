// Package sdlog logs to stderr with sd-daemon priority prefixes (ADR 0021):
// "<3>" error, "<4>" warning, "<6>" info at the start of every line, so
// journald stores each line at its priority and `journalctl -p err` works.
// When stderr is a terminal the prefixes are left out. It mirrors ocellus's
// src/log.h so both programs behave alike.
//
// Output goes through the standard log package, whose flags the program sets
// (main uses log.SetFlags(0): journald adds the timestamps). Do not turn the
// timestamp flags on: they would come before the prefix and journald would
// ignore it.
package sdlog

import (
	"fmt"
	"log"
	"os"
	"strings"
)

// Level is a message's priority.
type Level int

const (
	Error Level = iota
	Warning
	Info
)

// prefixes is decided once, at start-up: only when stderr is not a terminal.
var prefixes = !isTerminal(os.Stderr)

// Format returns msg with the level's prefix (when prefixes is true) at the
// start of every line. It has no trailing newline. Pure, for tests.
func Format(level Level, msg string, prefixes bool) string {
	if !prefixes {
		return msg
	}
	prio := "<6>"
	switch level {
	case Error:
		prio = "<3>"
	case Warning:
		prio = "<4>"
	}
	return prio + strings.ReplaceAll(strings.TrimSuffix(msg, "\n"), "\n", "\n"+prio)
}

func write(level Level, format string, args ...any) {
	log.Print(Format(level, fmt.Sprintf(format, args...), prefixes))
}

// Errorf logs a real failure: a photo, upload, camera or I/O error, a hook
// that failed, a fatal start-up error.
func Errorf(format string, args ...any) { write(Error, format, args...) }

// Warnf logs something recovered from or expected to heal: a retry, a
// reconnect, a client's bad request, a skipped optional step.
func Warnf(format string, args ...any) { write(Warning, format, args...) }

// Infof logs everything else.
func Infof(format string, args ...any) { write(Info, format, args...) }

// Fatalf logs at error priority, then exits with status 1 (like log.Fatalf).
func Fatalf(format string, args ...any) {
	write(Error, format, args...)
	os.Exit(1)
}
