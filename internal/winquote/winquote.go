// Package winquote implements the Windows command-line quoting rules exactly as
// documented for CommandLineToArgvW, plus a parser used to verify round-trips.
//
// Why this exists: on Windows, CreateProcessW takes ONE flat string. The shell does
// not split arguments; the child program does, using a convention (not a guarantee).
// Any agent that concatenates argv with POSIX-style quoting produces silent
// corruption. This package is the single authoritative implementation of the
// argv -> command line direction, and its inverse, so tools can validate themselves.
package winquote

import (
	"fmt"
	"strings"
	"unicode"
)

// cmdNeutralized are characters that double quotes DO protect when the command line
// is later re-parsed by cmd.exe (`cmd /c ...`). Forcing quotes for them costs
// nothing and removes the classic "commit message contained & and ran a second
// command" class of bugs.
const cmdNeutralized = "&|<>^()"

// cmdAlwaysSpecial are characters that quotes do NOT protect under cmd.exe:
// %VAR% expansion happens inside quotes, and !VAR! expands when delayed expansion
// is enabled. An argument containing these cannot be made safe by quoting alone —
// it must not be routed through cmd.exe.
const cmdAlwaysSpecial = "%!"

// NeedsSpace returns true if the argument cannot survive unquoted.
//
// Note: this is deliberately STRICTER than Python's subprocess.list2cmdline and
// MSVC's startup code, which do not consider a newline a quoting trigger. A raw
// newline inside an unquoted token is treated as whitespace by CommandLineToArgvW
// (isspace), so the argument silently splits into two.
func NeedsSpace(arg string) bool {
	if arg == "" {
		return true
	}
	return strings.IndexFunc(arg, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '\v', '\f', '"':
			return true
		}
		return false
	}) >= 0
}

// Unsafe reports characters that quoting cannot neutralize for cmd.exe.
// Empty result means the argument is safe to embed in a quoted `cmd /c` string.
func Unsafe(arg string) string {
	var found []rune
	for _, r := range arg {
		if strings.ContainsRune(cmdAlwaysSpecial, r) {
			found = append(found, r)
		}
	}
	return string(found)
}

// QuoteArg returns the command-line representation of a single argument.
// unsafe is the result of Unsafe(arg) and must be handled by the caller (usually by
// not using cmd.exe at all).
func QuoteArg(arg string) (quoted string, unsafe string) {
	unsafe = Unsafe(arg)
	needs := NeedsSpace(arg) || strings.ContainsAny(arg, cmdNeutralized)
	if !needs {
		return arg, unsafe
	}
	var b strings.Builder
	b.WriteByte('"')
	var backslashes int
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '\\':
			backslashes++
		case '"':
			// 2n+1 backslashes then a literal quote (stays inside the quoted token).
			b.WriteString(strings.Repeat("\\", 2*backslashes+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			b.WriteString(strings.Repeat("\\", backslashes))
			backslashes = 0
			b.WriteByte(arg[i])
		}
	}
	// Trailing backslashes must be doubled, otherwise they escape our closing quote.
	b.WriteString(strings.Repeat("\\", 2*backslashes))
	b.WriteByte('"')
	return b.String(), unsafe
}

// Quote builds a command line from argv using the MSVC/CommandLineToArgvW rules.
// It is the reference "list2cmdline" for Windows.
func Quote(argv []string) (string, error) {
	if len(argv) == 0 {
		return "", fmt.Errorf("winquote: empty argv")
	}
	parts := make([]string, len(argv))
	for i, a := range argv {
		q, _ := QuoteArg(a)
		parts[i] = q
	}
	return strings.Join(parts, " "), nil
}

// MustQuote panics on empty argv; convenience for constants.
func MustQuote(argv ...string) string {
	s, err := Quote(argv)
	if err != nil {
		panic(err)
	}
	return s
}

// Parse implements CommandLineToArgvW's documented splitting algorithm.
//
//	2n backslashes + "  ->  n backslashes, toggles in-quotes mode
//	2n+1 backslashes + " ->  n backslashes + literal ", does not toggle mode
//	n backslashes (no quote) -> n backslashes
//
// Parsing an empty string yields no arguments (the documented Windows behaviour for
// an empty command line differs; here it means "nothing to run").
func Parse(cmdline string) ([]string, error) {
	var args []string
	var cur strings.Builder
	started := false
	inQuotes := false
	var backslashes int

	writeBackslashes := func(n int) {
		if n > 0 {
			cur.WriteString(strings.Repeat("\\", n))
			started = true
		}
	}
	flush := func() {
		if started {
			args = append(args, cur.String())
			cur.Reset()
			started = false
		}
	}

	for i := 0; i < len(cmdline); i++ {
		c := cmdline[i]
		switch {
		case c == '\\':
			backslashes++
		case c == '"':
			if backslashes%2 == 1 {
				// Odd run: one backslash escapes the quote, the rest are literal.
				writeBackslashes(backslashes / 2)
				cur.WriteByte('"')
				started = true
				backslashes = 0
				continue
			}
			writeBackslashes(backslashes / 2)
			backslashes = 0
			inQuotes = !inQuotes
			started = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f':
			if inQuotes {
				writeBackslashes(backslashes)
				backslashes = 0
				cur.WriteByte(c)
				started = true
			} else {
				writeBackslashes(backslashes)
				backslashes = 0
				flush()
			}
		default:
			writeBackslashes(backslashes)
			backslashes = 0
			cur.WriteByte(c)
			started = true
		}
	}
	writeBackslashes(backslashes)
	flush()
	return args, nil
}

// RoundTrip checks Quote/Parse consistency and is used by tests and `wexec quote --verify`.
func RoundTrip(argv []string) error {
	cl, err := Quote(argv)
	if err != nil {
		return err
	}
	got, err := Parse(cl)
	if err != nil {
		return err
	}
	if len(got) != len(argv) {
		return fmt.Errorf("arg count %d != %d\n  cmdline: %q\n  parsed:  %#v", len(got), len(argv), cl, got)
	}
	for i := range got {
		if got[i] != argv[i] {
			return fmt.Errorf("arg %d %q != %q\n  cmdline: %q", i, got[i], argv[i], cl)
		}
	}
	return nil
}

// FuzzCharset is the alphabet used by property tests.
var FuzzCharset = []rune{'a', 'b', ' ', '\t', '\n', '"', '\\', '&', '|', '%', '^', '\'', 0x4e2d}

// RandomArgv builds a random argv for property testing.
func RandomArgv(seed uint64, maxArgs, maxLen int, rng func(n int) int) []string {
	n := rng(maxArgs) + 1
	out := make([]string, n)
	for i := range out {
		l := rng(maxLen)
		var b strings.Builder
		for j := 0; j < l; j++ {
			b.WriteRune(FuzzCharset[rng(len(FuzzCharset))])
		}
		out[i] = b.String()
	}
	return out
}

// IsPrintableish is a helper used by diagnostics to decide whether an argument
// should be rendered with escapes.
func IsPrintableish(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\t'
	})
}
