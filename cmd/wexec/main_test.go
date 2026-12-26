package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "wexec-cli")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "wexec")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic("build failed: " + err.Error())
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func run(t *testing.T, args ...string) (stdout, stderr string, exit int) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	exit = 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		} else {
			t.Fatalf("spawn %v: %v", args, err)
		}
	}
	return out.String(), errb.String(), exit
}

// TestQuoteVerifyIsTheDocumentedContract mirrors the examples in README and docs/ESCAPES.md:
// documentation that stops being true must fail the build.
func TestQuoteVerifyIsTheDocumentedContract(t *testing.T) {
	stdout, stderr, exit := run(t, "quote", "--verify", "--", "git", "commit", "-m", `fix: handle "quoted" & <angle> tokens`)
	if exit != 0 {
		t.Fatalf("exit %d, stderr %s", exit, stderr)
	}
	if want := `git commit -m "fix: handle \"quoted\" & <angle> tokens"` + "\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if !strings.Contains(stderr, "round-trip OK") {
		t.Errorf("missing verification line: %q", stderr)
	}
}

func TestParseShowsCollapsedArguments(t *testing.T) {
	stdout, _, exit := run(t, "parse", "--", `prog "C:\Program Files\x\" next arg`)
	if exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	if !strings.HasPrefix(stdout, "argc = 2") {
		t.Errorf("the trailing-backslash trap must show 2 args, got:\n%s", stdout)
	}
}

func TestLintExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		want int
		name string
	}{
		{[]string{"lint", "--shell", "powershell", "--", "git add . && git commit -m x"}, 2, "parse error on 5.1"},
		{[]string{"lint", "--shell", "powershell", "--", "robocopy a b /MIR"}, 1, "warn only"},
		{[]string{"lint", "--shell", "powershell", "--", "git status --short"}, 0, "clean"},
		{[]string{"lint", "--shell", "cmd", "--", "echo %PATH%"}, 0, "cmd note only"},
	}
	for _, c := range cases {
		if _, _, got := run(t, c.args...); got != c.want {
			t.Errorf("%s: exit %d, want %d", c.name, got, c.want)
		}
	}
}

func TestLintJSONShape(t *testing.T) {
	stdout, _, exit := run(t, "lint", "--json", "--shell", "powershell", "--", "rm -rf C:\\tmp")
	if exit != 2 {
		t.Fatalf("exit %d, want 2", exit)
	}
	var rep struct {
		Shell         string `json:"shell"`
		WorstSeverity string `json:"worstSeverity"`
		Findings      []struct {
			RuleID   string `json:"ruleId"`
			Severity string `json:"severity"`
			Why      string `json:"why"`
			Fix      string `json:"fix"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if rep.Shell != "powershell" || rep.WorstSeverity != "error" || len(rep.Findings) == 0 {
		t.Errorf("unexpected report: %+v", rep)
	}
	for _, f := range rep.Findings {
		if f.Why == "" || f.Fix == "" {
			t.Errorf("finding %s must explain and offer a fix", f.RuleID)
		}
	}
}

func TestRunDryRunDoesNotExecute(t *testing.T) {
	stdout, stderr, exit := run(t, "run", "--dry-run", "--json", "--", "touch", "should-not-exist-in-cwd")
	if exit != 0 {
		t.Fatalf("exit %d stderr %s", exit, stderr)
	}
	var res struct {
		Form        string `json:"form"`
		CommandLine string `json:"commandLine"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if res.Form != "argv" {
		t.Errorf("form %s", res.Form)
	}
	if _, err := os.Stat("should-not-exist-in-cwd"); err == nil {
		os.Remove("should-not-exist-in-cwd")
		t.Fatal("--dry-run executed the command")
	}
}

func TestRunPropagatesChildExitCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	_, _, exit := run(t, "run", "--", "/bin/sh", "-c", "exit 42")
	if exit != 42 {
		t.Errorf("exit %d, want 42", exit)
	}
}

func TestRunRefusesAntipatternUnderShell(t *testing.T) {
	stdout, stderr, exit := run(t, "run", "--shell", "powershell", "--", "git", "add", ".", "&&", "git", "commit")
	if exit == 0 {
		t.Fatalf("pre-flight lint must refuse (exit %d): %s %s", exit, stdout, stderr)
	}
	if !strings.Contains(stderr, "preflight=false") {
		t.Errorf("refusal must name the override flag: %s", stderr)
	}
}

func TestDoctorJSON(t *testing.T) {
	stdout, _, exit := run(t, "doctor", "--json")
	if exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	var env struct {
		Shells      []map[string]any `json:"shells"`
		Recommended string           `json:"recommended"`
		Reason      string           `json:"reason"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Shells) != 5 || env.Reason == "" {
		t.Errorf("doctor must report 5 shells and a reason: %+v", env)
	}
}

func TestScriptIsSingleQuotedAndBOMFree(t *testing.T) {
	stdout, _, exit := run(t, "script", "--", "git", "commit", "-m", `fix: "x" & $var`)
	if exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	if strings.HasPrefix(stdout, "\xef\xbb\xbf") {
		t.Error("script must be UTF-8 without BOM")
	}
	for _, want := range []string{
		`$ErrorActionPreference = 'Stop'`,
		`$PSNativeCommandArgumentPassing = 'Windows'`,
		`'fix: "x" & $var'`, // literal: no interpolation, no backslash escaping
		`exit $LASTEXITCODE`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("script missing %q:\n%s", want, stdout)
		}
	}
}

func TestSnippetAndEscapesAreEmbedded(t *testing.T) {
	stdout, _, exit := run(t, "snippet")
	if exit != 0 || !strings.Contains(stdout, "Windows execution rules") {
		t.Errorf("snippet must print the harness block (exit %d)", exit)
	}
	stdout, _, exit = run(t, "escapes")
	if exit != 0 || !strings.Contains(stdout, "Escape character") {
		t.Errorf("escapes must print the table (exit %d)", exit)
	}
}

func TestUsageExitCode(t *testing.T) {
	if _, _, exit := run(t); exit != 64 {
		t.Errorf("no args should exit 64 (EX_USAGE), got %d", exit)
	}
	if _, _, exit := run(t, "bogus"); exit != 64 {
		t.Errorf("unknown subcommand should exit 64, got %d", exit)
	}
}
