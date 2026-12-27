package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDryRunRendersExactCommandLine(t *testing.T) {
	// The program must be absent from PATH. Resolve() legitimately rewrites argv[0] into the
	// PATHEXT-resolved absolute path on Windows, and the first Windows CI run caught this test
	// asserting a bare `git` there - the rendering rules are what is under test, not the lookup.
	res, err := Run(Options{
		Argv:   []string{"wexec-absent-program", "commit", "-m", `fix: "x" & y`},
		DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `wexec-absent-program commit -m "fix: \"x\" & y"`
	if res.CommandLine != want {
		t.Errorf("CommandLine = %q, want %q", res.CommandLine, want)
	}
	if res.Form != "argv" {
		t.Errorf("Form = %s, want argv", res.Form)
	}
}

// TestResolveRendersLowercasePathext pins the Windows-only behaviour the smoke run depends on:
// argv[0] becomes an absolute path, and the extension is rendered as it exists on disk
// (`findstr.exe`), not as PATHEXT spells it (`findstr.EXE`). The directory part is inherited
// verbatim from PATH, so its casing belongs to the host and is not asserted.
func TestResolveRendersLowercasePathext(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PATHEXT resolution is Windows-only")
	}
	res, err := Run(Options{Argv: []string{"findstr", "/b", "x"}, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(res.ResolvedPath) {
		t.Errorf("ResolvedPath = %q, want an absolute path", res.ResolvedPath)
	}
	if base := filepath.Base(res.ResolvedPath); base != "findstr.exe" {
		t.Errorf("ResolvedPath base = %q, want %q", base, "findstr.exe")
	}
	if !strings.HasPrefix(res.CommandLine, res.ResolvedPath) {
		t.Errorf("CommandLine = %q, want it to start with %q", res.CommandLine, res.ResolvedPath)
	}
	if strings.Contains(res.ResolvedPath, ".EXE") {
		t.Errorf("PATHEXT extension must be rendered lowercase: %q", res.ResolvedPath)
	}
}

func TestEmptyArgvIsUsageError(t *testing.T) {
	if _, err := Run(Options{}); err == nil || !strings.Contains(err.Error(), "argv required") {
		t.Fatalf("want usage error, got %v", err)
	}
}

func TestUnknownShellIsUsageError(t *testing.T) {
	if _, err := Run(Options{Argv: []string{"x"}, Shell: "fish"}); err == nil {
		t.Fatal("want error for unknown shell")
	}
}

func TestRunCapturesStreamsSeparately(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	res, err := Run(Options{Argv: []string{"/bin/sh", "-c", "echo out; echo err 1>&2; exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "out" {
		t.Errorf("stdout = %q", res.Stdout)
	}
	if strings.TrimSpace(res.Stderr) != "err" {
		t.Errorf("stderr = %q", res.Stderr)
	}
	if res.ExitCode != 3 {
		t.Errorf("exit = %d, want 3", res.ExitCode)
	}
	if res.TimedOut {
		t.Error("must not report a timeout")
	}
	if res.DurationMs < 0 {
		t.Errorf("bad duration %d", res.DurationMs)
	}
}

func TestRunPassesDataAsOneArgument(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses printf")
	}
	payload := "a b\t\"c\" 'd' $HOME * ? & | ; \n"
	res, err := Run(Options{Argv: []string{"/bin/sh", "-c", `printf '%s' "$1"`, "sh", payload}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != payload {
		t.Errorf("payload corrupted:\n got %q\nwant %q", res.Stdout, payload)
	}
}

func TestRunSetsUTF8Env(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	res, err := Run(Options{Argv: printEnvArgv("PYTHONUTF8"), UTF8Env: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "1" {
		t.Errorf("PYTHONUTF8 = %q, want 1", res.Stdout)
	}
}

func TestEnvOverrideBeatsParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	t.Setenv("WEXEC_TEST_VAR", "parent")
	res, err := Run(Options{Argv: printEnvArgv("WEXEC_TEST_VAR"), Env: map[string]string{"WEXEC_TEST_VAR": "child"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "child" {
		t.Errorf("got %q, want child", res.Stdout)
	}
}

func TestTimeoutKillsProcessTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	// The parent sleeps; a grandchild sleeps too. A parent-only kill would leave the
	// grandchild writing after the timeout, which is exactly the "port still held" bug.
	start := time.Now()
	dir := t.TempDir()
	// Parent sleeps; a backgrounded grandchild sleeps too. A parent-only kill leaves the
	// grandchild alive, which is the harness bug that shows up as "port still in use".
	argv := []string{"/bin/sh", "-c", "sleep 30 & sleep 30; echo should-not-print > " + filepath.Join(dir, "late")}
	res, err := Run(Options{Argv: argv, Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut || !res.Killed {
		t.Fatalf("want timedOut+killed, got %+v", res)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("timeout not enforced: took %s", d)
	}
	if len(res.Notes) == 0 {
		t.Error("timeout must be explained in notes")
	}
}

func TestMissingExecutableIsReportedNotThrown(t *testing.T) {
	res, err := Run(Options{Argv: []string{definitelyMissingBinary()}})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Errorf("want non-zero exit for a missing program, got %+v", res)
	}
	if res.Err == "" {
		t.Error("want the underlying error text for attribution")
	}
}

func TestShellWrapping(t *testing.T) {
	for _, sh := range []string{"cmd", "powershell", "pwsh", "bash"} {
		res, err := Run(Options{Argv: []string{"git", "commit", "-m", `x "y"`}, Shell: sh, DryRun: true})
		if err != nil {
			t.Fatalf("%s: %v", sh, err)
		}
		if !strings.HasPrefix(res.Form, "shell:") {
			t.Errorf("%s: form %s", sh, res.Form)
		}
		if len(res.Notes) == 0 {
			t.Errorf("%s: routing through a shell must be disclosed in notes", sh)
		}
	}
}

// Regression: `wexec run --shell cmd -- 'exit /b 3'` used to drop argv[0] before quoting, so a
// single-argument payload reached winquote as an empty list and the whole run failed with
// "winquote: empty argv". The payload is a command line for cmd.exe's parser, quoted exactly once.
func TestCmdShellSinglePayload(t *testing.T) {
	res, err := Run(Options{Argv: []string{"exit /b 3"}, Shell: "cmd", DryRun: true})
	if err != nil {
		t.Fatalf("single-argument cmd payload: %v", err)
	}
	if !strings.Contains(res.CommandLine, `/c "exit /b 3"`) {
		t.Errorf("want the payload quoted once, got %q", res.CommandLine)
	}
	if strings.Contains(res.CommandLine, `\"`) {
		t.Errorf("cmd.exe cannot parse backslash-escaped quotes: %q", res.CommandLine)
	}
}

func TestParseEnv(t *testing.T) {
	m, err := ParseEnv([]string{"A=1", "B=x=y"})
	if err != nil {
		t.Fatal(err)
	}
	if m["A"] != "1" || m["B"] != "x=y" {
		t.Errorf("got %v", m)
	}
	if _, err := ParseEnv([]string{"novalue"}); err == nil {
		t.Error("want error for KEY without =")
	}
}

func TestMergeEnvKeepsLastWriteWinsWithoutDuplicates(t *testing.T) {
	out := mergeEnv([]string{"PATH=/x", "LANG=C"}, map[string]string{"lang": "en", "NEW": "1"})
	joined := strings.ToLower(strings.Join(out, "\n"))
	if strings.Count(joined, "lang=") != 1 {
		t.Errorf("duplicate key: %v", out)
	}
	if !strings.Contains(joined, "lang=en") {
		t.Errorf("case-insensitive override failed: %v", out)
	}
	if !strings.Contains(joined, "new=1") {
		t.Errorf("append failed: %v", out)
	}
}

func TestResolveOnNonWindowsIsIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows resolves PATHEXT")
	}
	if got := Resolve("git"); got != "git" {
		t.Errorf("Resolve = %q", got)
	}
}

func printEnvArgv(key string) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/c", "echo %" + key + "%"}
	}
	return []string{"/bin/sh", "-c", `printf '%s' "` + `$` + key + `"`}
}

func TestResultJSONShape(t *testing.T) {
	// The Result struct is the machine API agents consume: it must stay JSON-complete.
	res := Result{Form: "argv", CommandLine: "x", ExitCode: 1, Stdout: "o", Stderr: "e", TimedOut: true}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"form", "commandLine", "exitCode", "stdout", "stderr", "timedOut"} {
		if !strings.Contains(string(b), `"`+key+`"`) {
			t.Errorf("result JSON missing %s: %s", key, b)
		}
	}
}

func definitelyMissingBinary() string {
	return filepath.Join(os.TempDir(), "wexec-does-not-exist-9df7b2")
}
