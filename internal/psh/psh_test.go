package psh

import (
	"strings"
	"testing"
)

func TestSingleQuoteIsLiteral(t *testing.T) {
	cases := map[string]string{
		`x`:                  "'x'",
		`a b`:                "'a b'",
		`$env:SECRET`:        "'$env:SECRET'", // no interpolation
		"it's":               "'it''s'",       // doubling, not backslash
		"a`b":                "'a`b'",         // backtick inert inside '...'
		`"quoted" & | ; $()`: `'"quoted" & | ; $()'`,
		"":                   "''",
	}
	for in, want := range cases {
		if got := SingleQuote(in); got != want {
			t.Errorf("SingleQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestDoubleQuoteEscapesInterpolation(t *testing.T) {
	got := DoubleQuote("cost `u is $5 & 100%")
	if !strings.HasPrefix(got, `"`) || !strings.HasSuffix(got, `"`) {
		t.Fatalf("not quoted: %s", got)
	}
	if !strings.Contains(got, "``u") {
		t.Errorf("backtick must be escaped: %s", got)
	}
	if !strings.Contains(got, "`$5") {
		t.Errorf("$ must be escaped: %s", got)
	}
}

func TestChainOperatorsOnlyOnCore(t *testing.T) {
	if SupportsChainOperators(Desktop) {
		t.Error("Windows PowerShell 5.1 has no && / || : this is the single most common agent syntax error")
	}
	if !SupportsChainOperators(Core) {
		t.Error("PowerShell 7 supports pipeline chain operators")
	}
}

func TestNativeCommandWarnsOnLegacyQuoteLoss(t *testing.T) {
	_, w, err := NativeCommand(Desktop, []string{"git", "commit", "-m", `fix: "x"`})
	if err != nil {
		t.Fatal(err)
	}
	if len(w) == 0 {
		t.Fatal("expected a warning about embedded quotes under 5.1 legacy argument passing")
	}
	if !strings.Contains(w[0], "PSNativeCommandArgumentPassing") {
		t.Errorf("warning should name the mechanism, got %q", w[0])
	}
	_, w2, err := NativeCommand(Core, []string{"git", "commit", "-m", `fix: "x"`})
	if err != nil {
		t.Fatal(err)
	}
	if len(w2) != 0 {
		t.Errorf("pwsh 7.3+ Windows mode preserves quotes; unexpected warning %v", w2)
	}
}

func TestNativeCommandEmptyArg(t *testing.T) {
	cmd, w, err := NativeCommand(Core, []string{"git", "commit", "-m", ""})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cmd, `""`) {
		t.Errorf("empty argument must be rendered explicitly: %s", cmd)
	}
	if len(w) != 0 {
		t.Errorf("no warning expected on Core, got %v", w)
	}
	if _, w, _ := NativeCommand(Desktop, []string{"git", "commit", "-m", ""}); len(w) == 0 {
		t.Error("5.1 legacy mode drops empty arguments: expected a warning")
	}
}

func TestInvokeArgsAreHardened(t *testing.T) {
	for _, v := range []Version{Desktop, Core} {
		argv := InvokeArgs(v, "Get-Process")
		joined := strings.Join(argv, " ")
		for _, must := range []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command"} {
			if !strings.Contains(joined, must) {
				t.Errorf("%s missing %s in %s", v, must, joined)
			}
		}
		if argv[0] == "pwsh" && !strings.Contains(joined, "-Command") {
			t.Error("pwsh first positional is -File: -Command must be explicit")
		}
		if !strings.Contains(joined, "[Console]::OutputEncoding") {
			t.Error("preamble must force UTF-8 console output")
		}
		if v == Core && !strings.Contains(joined, "$PSNativeCommandArgumentPassing='Windows'") {
			t.Error("pwsh must pin native argument passing to Windows mode")
		}
	}
	if got := InvokeArgs(Desktop, "x")[0]; got != "powershell" {
		t.Errorf("5.1 executable is powershell, got %s", got)
	}
	if got := InvokeArgs(Core, "x")[0]; got != "pwsh" {
		t.Errorf("7 executable is pwsh, got %s", got)
	}
}

func TestFileArgsRecommendedForLongPayloads(t *testing.T) {
	argv := FileArgs(Core, "C:\\tmp\\task.ps1", "-Force")
	if argv[len(argv)-3] != "-File" || argv[len(argv)-1] != "-Force" {
		t.Fatalf("unexpected tail: %v", argv)
	}
	if !strings.Contains(strings.Join(argv, " "), "task.ps1") {
		t.Errorf("script path missing: %v", argv)
	}
}

func TestPreambleDoesNotNestQuotes(t *testing.T) {
	// The preamble is embedded in a -Command argument; a double quote in it would need
	// shell-level escaping and re-introduce the nesting problem R2 forbids.
	if strings.Contains(Preamble(Core), `"`) {
		t.Error("preamble must avoid double quotes so it survives one parse pass")
	}
}

func BenchmarkNativeArg(b *testing.B) {
	for i := 0; i < b.N; i++ {
		NativeArg(`C:\Program Files\x\"y"`)
	}
}
