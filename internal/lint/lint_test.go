package lint

import (
	"os"
	"testing"
)

// TestEmbeddedRulesUpToDate guarantees rules/antipatterns.json is the single source of
// truth: CI fails if someone edits one copy.
func TestEmbeddedRulesUpToDate(t *testing.T) {
	canonical, err := os.ReadFile("../../rules/antipatterns.json")
	if err != nil {
		t.Fatalf("read canonical rules: %v", err)
	}
	if string(canonical) != embeddedRulesJSON {
		t.Fatal("internal/lint/rules_gen.go is stale; run: go generate ./internal/lint/")
	}
}

func TestRulesetLoads(t *testing.T) {
	rs, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(rs.Rules) < 25 {
		t.Fatalf("expected a substantial ruleset, got %d rules", len(rs.Rules))
	}
	seen := map[string]bool{}
	for _, r := range rs.Rules {
		if seen[r.ID] {
			t.Errorf("duplicate rule id %s", r.ID)
		}
		seen[r.ID] = true
		switch r.Severity {
		case SevError, SevWarn, SevInfo:
		default:
			t.Errorf("rule %s has invalid severity %q", r.ID, r.Severity)
		}
		if r.Why == "" || r.Fix == "" {
			t.Errorf("rule %s must explain why and give a fix", r.ID)
		}
	}
}

func TestCheckDetectsKnownAntipatterns(t *testing.T) {
	rs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		shell   string
		command string
		wantID  string
	}{
		{"powershell", `git add . && git commit -m "x"`, "PS51-CHAIN"},
		{"powershell", `npm install`, "NPM-CMD-SHIM"},
		{"powershell", `curl -sSL https://x/y | tar xz`, "PS-ALIAS-CURL"},
		{"powershell", `Get-Process | grep node`, "POSIX-ONLY-TOOLS"},
		{"powershell", `rm -rf C:\tmp\build`, "RM-RF"},
		{"powershell", `mkdir -p C:\out\build`, "MKDIR-P"},
		{"powershell", `echo hi > /dev/null`, "SH-REDIRECT-DEVNULL"},
		{"cmd", `echo $HOME`, "CMD-VAR-SYNTAX"},
		{"cmd", `set X=$(date)`, "POSIX-COMMAND-SUBST"},
		{"cmd", `cmd /c "dir /b && echo done"`, "CMD-QUOTE-STRIP"},
		{"powershell", `wmic process list`, "WMIC-REMOVED"},
		{"powershell", `Stop-Process -Name node`, "PROCESS-KILL-TREE"},
		{"powershell", `robocopy a b /MIR`, "ROBOCOPY-EXITCODE"},
		{"powershell", `pwsh Get-Process`, "PWSH-POSITIONAL-FILE"},
		{"powershell", `Write-Host "price ` + "`${x}" + `" ; if ($?) { exit 0 }`, "EXIT-VS-DOLLARQ"},
		{"bash", `sudo apt-get install -y make`, "SUDO"},
		{"cmd", `copy a b & del c`, "CMD-AND-IN-STRING"},
		{"bash", `schtasks /query /fo CSV /v | grep -i comfy`, "MSYS-PATHCONV"},
		{"bash", `for f in a b; do cp "$f" "${f=v3}.bak"; done`, "BASH-DEFAULT-SIDE-EFFECT"},
		{"bash", `nohup ffmpeg -i in.mp4 out.mp4 > build.log 2>&1 &`, "BG-TRAILING-AMP"},
		{"bash", `python -I audit.py`, "PYTHON-ISOLATED-ENV"},
	}
	for _, c := range cases {
		rep := rs.Check(c.shell, c.command)
		found := false
		for _, f := range rep.Findings {
			if f.RuleID == c.wantID {
				found = true
			}
		}
		if !found {
			t.Errorf("shell=%s command=%q: expected rule %s, got %v", c.shell, c.command, c.wantID, ids(rep.Findings))
		}
	}
}

func TestCheckIgnoresCleanCommands(t *testing.T) {
	rs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	clean := []string{
		`git status --short`,
		`Get-ChildItem -LiteralPath C:\src -Recurse -File | Select-String -Pattern TODO`,
		`Remove-Item -LiteralPath C:\tmp\build -Recurse -Force`,
		`curl.exe -sSL -o out.tar.gz https://example.com/x.tar.gz`,
	}
	for _, c := range clean {
		if rep := rs.Check("powershell", c); len(rep.Findings) != 0 {
			t.Errorf("clean command flagged: %q -> %v", c, ids(rep.Findings))
		}
	}
	// direct form never lints shell syntax.
	if rep := rs.Check("direct", `echo $(date) > /dev/null`); len(rep.Findings) != 0 {
		t.Errorf("direct form must not apply shell rules, got %v", ids(rep.Findings))
	}
	// The Git Bash forms that are correct must stay clean, including the double-slash
	// workaround and the side-effect-free default expansion.
	bashClean := []string{
		`taskkill //PID 1234 //T //F`,
		`out="mix_${p:-house_vertical}.json"; echo "$out"`,
		`for prof in house platform; do echo "mix_${prof}.json"; done`,
		`ffmpeg -i in.mp4 -c:a aac -b:a 192k out.m4a > build.log 2>&1`,
		`MSYS2_ARG_CONV_EXCL='*' schtasks //query //fo CSV`,
	}
	for _, c := range bashClean {
		if rep := rs.Check("bash", c); len(rep.Findings) != 0 {
			t.Errorf("clean bash command flagged: %q -> %v", c, ids(rep.Findings))
		}
	}
}

func TestExitCodes(t *testing.T) {
	rs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := rs.Check("powershell", `git add . && git commit -m x`).ExitCode(); got != 2 {
		t.Errorf("error finding should exit 2, got %d", got)
	}
	if got := rs.Check("powershell", `robocopy a b /MIR`).ExitCode(); got != 1 {
		t.Errorf("warn finding should exit 1, got %d", got)
	}
	if got := rs.Check("powershell", `git status`).ExitCode(); got != 0 {
		t.Errorf("clean should exit 0, got %d", got)
	}
}

func TestCheckArgvReportsUnfixablePercent(t *testing.T) {
	rs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	rep := rs.CheckArgv([]string{"cmd", "/c", "echo", "%PATH%"})
	if len(rep.Notes) == 0 {
		t.Fatal("expected a note about % not being neutralized by quotes")
	}
	if rep.ExitCode() != 0 {
		t.Errorf("a note is not a finding; exit %d", rep.ExitCode())
	}
}

func TestParseRejectsBadRegex(t *testing.T) {
	if _, err := Parse([]byte(`{"rules":[{"id":"X","pattern":"(","severity":"error","why":"w","fix":"f"}]}`)); err == nil {
		t.Fatal("expected compile error for invalid pattern")
	}
}

func ids(fs []Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.RuleID
	}
	return out
}
