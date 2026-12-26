// Package psh implements the PowerShell layer of the Windows Execution Contract:
// how to embed a literal string into a -Command string, how to pass argv to a native
// program without losing quotes, and what to prepend so output is UTF-8.
package psh

import (
	"fmt"
	"strings"
)

// Version identifies which PowerShell flavour we are targeting. Behaviour differs in
// ways that break agents, most notably `&&`.
type Version int

const (
	// Desktop is Windows PowerShell 5.1 (ships with Windows, .NET Framework).
	Desktop Version = 51
	// Core is PowerShell 7.x (pwsh).
	Core Version = 7
)

// String renders the flavour name used in diagnostics.
func (v Version) String() string {
	if v == Core {
		return "pwsh 7+"
	}
	return "Windows PowerShell 5.1"
}

// SupportsChainOperators reports whether `a && b` / `a || b` parse.
// Windows PowerShell 5.1 has NO pipeline chain operators: the agent's `cmd1 && cmd2`
// is a hard parse error there.
func SupportsChainOperators(v Version) bool { return v == Core }

// RequiresExplicitCommand reports whether `-c`/`-Command` must be given explicitly.
// pwsh changed the first positional parameter from -Command to -File, so
// `pwsh "Get-Process"` tries to open a FILE named "Get-Process".
func RequiresExplicitCommand(v Version) bool { return true }

// SingleQuote renders s as a PowerShell single-quoted string literal.
// In PowerShell, single quotes are the ONLY non-interpolating quoting form; the escape
// for an embedded single quote is another single quote (not a backslash).
func SingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// DoubleQuote renders s as a PowerShell double-quoted string literal, escaping the
// backtick (the escape character), `$` (subexpression) and `"` themselves.
// Use it only when interpolation of $PSHOME-style variables is required.
func DoubleQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '`', '$', '"':
			b.WriteRune('`')
			b.WriteRune(r)
		case '\n':
			b.WriteString("`n")
		case '\r':
			b.WriteString("`r")
		case '\t':
			b.WriteString("`t")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// NativeArg quotes one argv element for PowerShell's native-command argument passing.
//
// PowerShell 7.3+ with $PSNativeCommandArgumentPassing = "Windows" applies the
// CommandLineToArgvW rules; the legacy mode (all of 5.1, and 7.x before 7.3) DROPS
// embedded double quotes, so any argument containing a quote is corrupted.
// That asymmetry is the single most reported "the agent mangled my quotes" bug.
func NativeArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\n\"&|<>();,$'`") {
		return arg
	}
	// Delegate to the Windows convention; callers targeting 5.1 must use a file instead.
	return quoteWindowsConvention(arg)
}

func quoteWindowsConvention(arg string) string {
	var b strings.Builder
	b.WriteByte('"')
	var back int
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '\\':
			back++
		case '"':
			b.WriteString(strings.Repeat("\\", 2*back+1))
			b.WriteByte('"')
			back = 0
		default:
			b.WriteString(strings.Repeat("\\", back))
			back = 0
			b.WriteByte(arg[i])
		}
	}
	b.WriteString(strings.Repeat("\\", 2*back))
	b.WriteByte('"')
	return b.String()
}

// NativeCommand builds `prog args...` for a given PowerShell flavour and returns the
// safest form available plus a warning when the flavour cannot represent the argv.
func NativeCommand(v Version, argv []string) (cmd string, warnings []string, err error) {
	if len(argv) == 0 {
		return "", nil, fmt.Errorf("psh: empty argv")
	}
	parts := make([]string, len(argv))
	for i, a := range argv {
		if strings.Contains(a, `"`) && v == Desktop {
			warnings = append(warnings, fmt.Sprintf(
				"arg %d contains a double quote; Windows PowerShell 5.1 drops embedded quotes when calling native programs (legacy $PSNativeCommandArgumentPassing). Run a .ps1 file with the arg as a variable, or use pwsh 7.3+", i))
		}
		if a == "" && v == Desktop {
			warnings = append(warnings, fmt.Sprintf(
				"arg %d is empty; PowerShell 5.1 legacy mode drops empty arguments entirely", i))
		}
		parts[i] = NativeArg(a)
	}
	return strings.Join(parts, " "), dedupe(warnings), nil
}

// Preamble is the encoding/behaviour block that MUST prefix any -Command payload.
// Without it, non-ASCII output is mojibake on zh-CN/en-US Windows and progress bars
// corrupt captured stdout.
func Preamble(v Version) string {
	b := strings.Builder{}
	// UTF-8 for the console and for pipes; also neutralises the 5.1 ASCII default.
	b.WriteString("$ProgressPreference='SilentlyContinue'; ")
	b.WriteString("[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false); ")
	b.WriteString("$OutputEncoding=[Console]::OutputEncoding; ")
	b.WriteString("$ErrorActionPreference='Stop'; ")
	if v == Core {
		b.WriteString("$PSNativeCommandArgumentPassing='Windows'; ")
	}
	return strings.TrimSuffix(b.String(), " ")
}

// InvokeArgs returns the argv for launching PowerShell non-interactively.
// -NoProfile is not optional: user profiles print banners, redefine aliases and can
// prompt, which stalls agents and pollutes stdout.
func InvokeArgs(v Version, command string) []string {
	exe := "pwsh"
	if v == Desktop {
		exe = "powershell"
	}
	return []string{
		exe,
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-Command", Preamble(v) + " " + command,
	}
}

// FileArgs returns the argv for running a script file. This is the RECOMMENDED path for
// anything longer than one pipeline: no second parsing pass, no quote nesting.
func FileArgs(v Version, path string, args ...string) []string {
	exe := "pwsh"
	if v == Desktop {
		exe = "powershell"
	}
	out := []string{exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path}
	return append(out, args...)
}

// ExitCodeSnippet returns the PowerShell expression that turns the last native exit
// code into the script's exit code. `$?` is NOT an exit code and in 5.1 it flips on any
// stderr write by a native program.
func ExitCodeSnippet() string { return "exit $LASTEXITCODE" }

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
