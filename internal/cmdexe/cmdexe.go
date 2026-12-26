// Package cmdexe models the cmd.exe layer: the second parser that runs *before*
// CommandLineToArgvW, and the reason `cmd /c` is the single largest source of
// agent command corruption on Windows.
package cmdexe

import (
	"strconv"
	"strings"
)

// Operators that split a cmd.exe command line when they appear unquoted.
var operators = []string{"&&", "||", "|", "&", ">", ">>", "<", "2>", "1>"}

// CaretEscape makes a literal string safe inside an unquoted cmd.exe command.
// This is what you need when you MUST build a cmd string (you usually should not).
func CaretEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '(', ')', '<', '>', '&', '|', '^', '"', '%', '!':
			b.WriteByte('^')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// StripQuoteRule implements the documented `cmd /c "..."` quote-stripping behaviour,
// which is the reason agents see "command not found" or silently truncated output when
// they wrap a compound command in quotes.
//
// cmd removes the outer quotes only if ALL of these hold:
//  1. the first character is a double quote;
//  2. there are more than two quote characters in total;
//  3. no unquoted whitespace/special character between the first quote and the
//     second-to-last quote (i.e. no "&<>"-style metachar inside);
//  4. the string does not contain exactly one whitespace-separated command wrapped
//     entirely in quotes.
//
// Instead of reproducing every quirk, we report whether stripping is *predictable*.
type StripVerdict struct {
	WillStrip       bool     `json:"willStrip"`
	Reason          string   `json:"reason"`
	TotalQuotes     int      `json:"totalQuotes"`
	RecommendDirect bool     `json:"recommendDirect"`
	Notes           []string `json:"notes,omitempty"`
}

// AnalyzeCmdC inspects the argument that would follow `cmd /c`.
func AnalyzeCmdC(s string) StripVerdict {
	v := StripVerdict{}
	v.TotalQuotes = strings.Count(s, `"`)
	switch {
	case !strings.HasPrefix(s, `"`):
		v.WillStrip = false
		v.Reason = "no leading quote: cmd passes the string through, metacharacters act at the outer level"
	case v.TotalQuotes < 3:
		v.WillStrip = false
		v.Reason = "fewer than 3 quotes: outer quotes are preserved and become part of the program name"
	case strings.ContainsAny(firstInnerSegment(s), "&<>|"):
		v.WillStrip = false
		v.Reason = "metacharacter before the last quote: cmd keeps the quotes (rule 3 fails)"
	default:
		v.WillStrip = true
		v.Reason = "leading quote, >=3 quotes, no early metacharacter: cmd strips the outer pair"
	}
	v.RecommendDirect = true

	var notes []string
	for _, op := range operators {
		if idx := indexUnquoted(s, op); idx >= 0 {
			notes = append(notes, "unquoted "+op+" at offset "+strconv.Itoa(idx)+" will be honoured by cmd, splitting the command")
		}
	}
	if strings.Contains(s, "%") {
		notes = append(notes, "% is expanded by cmd even inside quotes; use %% in a batch file or avoid cmd")
	}
	if strings.Contains(s, "!") {
		notes = append(notes, "! is expanded when delayed expansion is enabled (setlocal EnableDelayedExpansion)")
	}
	if strings.Contains(s, "^") {
		notes = append(notes, "^ is cmd's escape character; a stray ^ before EOL is swallowed")
	}
	v.Notes = notes
	return v
}

// firstInnerSegment returns the text between the first quote and the last quote.
func firstInnerSegment(s string) string {
	last := strings.LastIndex(s, `"`)
	if last <= 0 {
		return s
	}
	return s[1:last]
}

// indexUnquoted finds op outside of double quotes. cmd honours ^ escaping, so skip
// escaped characters too.
func indexUnquoted(s, op string) int {
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '^':
			i++
		case s[i] == '"':
			inQuotes = !inQuotes
		case !inQuotes && strings.HasPrefix(s[i:], op):
			return i
		}
	}
	return -1
}
