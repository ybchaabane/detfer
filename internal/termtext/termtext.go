// Package termtext makes remote text safe to print on a terminal.
package termtext

import (
	"fmt"
	"os"
	"strings"
	"unicode"
)

// Safe replaces control characters, including escape sequences that could
// rewrite the screen, title, or clipboard, with visible \xNN escapes. Carriage
// returns become newlines; newlines and tabs are kept.
func Safe(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r == '\r':
			b.WriteByte('\n')
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, "\\x%02X", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ForFile applies Safe only when f is a terminal, so redirected logs keep
// their original bytes.
func ForFile(f *os.File, raw string) string {
	if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		return Safe(raw)
	}
	return raw
}
