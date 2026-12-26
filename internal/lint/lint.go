// Package lint turns rules/antipatterns.json into a pre-flight check.
//
// The point of linting is to cut the retry loop: an agent that gets "InvalidEndOfLine"
// from PowerShell learns nothing about quoting and tries three more quoting variants.
// A pre-flight rule tells it the exact rewrite before anything executes.
package lint

//go:generate go run ./gen ../../rules/antipatterns.json

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"wexec/internal/winquote"
)

// embeddedRulesJSON is generated from ../rules/antipatterns.json by ./gen
// (see go.mod dir internal/lint). TestEmbeddedRulesUpToDate fails CI if it drifts.

// Severity ordering used for exit codes.
const (
	SevError = "error"
	SevWarn  = "warn"
	SevInfo  = "info"
)

// Rule is one antipattern.
type Rule struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Shells     []string `json:"shells"`
	Pattern    string   `json:"pattern"`
	Severity   string   `json:"severity"`
	Why        string   `json:"why"`
	Fix        string   `json:"fix"`
	FixExample string   `json:"fixExample"`
	Context    string   `json:"context"` // "" = command, "doctor" = environment note

	re *regexp.Regexp
}

// Ruleset is the loaded file.
type Ruleset struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Rules   []Rule `json:"rules"`
}

// Finding is one rule hit.
type Finding struct {
	RuleID     string `json:"ruleId"`
	Title      string `json:"title"`
	Severity   string `json:"severity"`
	Shell      string `json:"shell"`
	Match      string `json:"match"`
	Offset     int    `json:"offset"`
	Why        string `json:"why"`
	Fix        string `json:"fix"`
	FixExample string `json:"fixExample,omitempty"`
}

// Report is the full lint result.
type Report struct {
	Shell         string    `json:"shell"`
	Command       string    `json:"command"`
	Findings      []Finding `json:"findings"`
	WorstSeverity string    `json:"worstSeverity"`
	Notes         []string  `json:"notes,omitempty"`
}

// Load parses and compiles the embedded ruleset.
func Load() (*Ruleset, error) { return Parse([]byte(embeddedRulesJSON)) }

// Parse compiles a ruleset from JSON.
func Parse(data []byte) (*Ruleset, error) {
	var rs Ruleset
	if err := json.Unmarshal(data, &rs); err != nil {
		return nil, fmt.Errorf("lint: bad rules JSON: %w", err)
	}
	for i := range rs.Rules {
		r := &rs.Rules[i]
		if r.Pattern == "PROBE_ONLY" {
			continue
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("lint: rule %s: %w", r.ID, err)
		}
		r.re = re
	}
	sort.Slice(rs.Rules, func(i, j int) bool { return rs.Rules[i].ID < rs.Rules[j].ID })
	return &rs, nil
}

// Check lints a single command string as it would be handed to shell.
// shell is one of: cmd, powershell, bash, direct (no shell at all).
func (rs *Ruleset) Check(shell, command string) *Report {
	rep := &Report{Shell: shell, Command: command, WorstSeverity: "none"}
	if shell == "direct" {
		// No shell parsing happens; only the child's own conventions apply.
		rep.Notes = append(rep.Notes, "direct: argv reaches the program without shell re-parsing; quoting is handled by winquote")
		return rep
	}
	for i := range rs.Rules {
		r := &rs.Rules[i]
		if r.re == nil || r.Context == "doctor" {
			continue
		}
		if !shellMatches(r.Shells, shell) {
			continue
		}
		m := r.re.FindStringIndex(command)
		if m == nil {
			continue
		}
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     r.ID,
			Title:      r.Title,
			Severity:   r.Severity,
			Shell:      shell,
			Match:      command[m[0]:m[1]],
			Offset:     m[0],
			Why:        r.Why,
			Fix:        r.Fix,
			FixExample: r.FixExample,
		})
		if rank(r.Severity) > rank(rep.WorstSeverity) {
			rep.WorstSeverity = r.Severity
		}
	}
	return rep
}

// CheckArgv lints an argv vector: it verifies the quoting is representable and reports
// POSIX-isms that survived into the arguments.
func (rs *Ruleset) CheckArgv(argv []string) *Report {
	cl, err := winquote.Quote(argv)
	rep := &Report{Shell: "direct", WorstSeverity: "none"}
	if err != nil {
		rep.Findings = append(rep.Findings, Finding{RuleID: "EMPTY-ARGV", Title: "Empty argv", Severity: SevError, Why: err.Error()})
		rep.WorstSeverity = SevError
		return rep
	}
	rep.Command = cl
	if back, perr := winquote.Parse(cl); perr != nil || strings.Join(back, "\x00") != strings.Join(argv, "\x00") {
		rep.Findings = append(rep.Findings, Finding{
			RuleID: "QUOTE-LOSS", Title: "Command line does not round-trip", Severity: SevError,
			Why: "the encoded command line parses back to different arguments",
			Fix: "use wexec quote --verify to inspect",
		})
		rep.WorstSeverity = SevError
	}
	for i, a := range argv {
		if u := winquote.Unsafe(a); u != "" {
			rep.Notes = append(rep.Notes, fmt.Sprintf("arg %d contains %q: safe for CreateProcess, NOT safe if re-quoted through cmd /c", i, u))
		}
	}
	return rep
}

func shellMatches(list []string, shell string) bool {
	if len(list) == 0 {
		return true
	}
	for _, s := range list {
		if s == shell {
			return true
		}
	}
	return false
}

func rank(s string) int {
	switch s {
	case SevError:
		return 3
	case SevWarn:
		return 2
	case SevInfo:
		return 1
	default:
		return 0
	}
}

// ExitCode maps a report to a process exit code: 2 = errors, 1 = warnings, 0 = clean.
func (r *Report) ExitCode() int {
	switch r.WorstSeverity {
	case SevError:
		return 2
	case SevWarn:
		return 1
	default:
		return 0
	}
}
