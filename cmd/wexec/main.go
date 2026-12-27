// Command wexec is the reference implementation of the Windows Execution Contract.
//
//	wexec quote  -- git commit -m 'fix: "x" & y'   render the exact CreateProcessW string
//	wexec parse  -- 'prog "a b" c'                 show what the child program will receive
//	wexec lint   --shell powershell -- 'git st && git push'
//	                                             pre-flight POSIX-ism detector (exit 2 on error)
//	wexec run    -- npm.cmd ci                    argv-first execution, UTF-8, JSON result
//	wexec doctor                                  which shells exist and which to use
//	wexec script --out build.ps1 -- ...           emit a .ps1 instead of a quoted one-liner
//	wexec snippet                                 the AGENTS.md block to paste into a harness
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"wexec/internal/assets"
	"wexec/internal/cmdexe"
	"wexec/internal/doctor"
	"wexec/internal/lint"
	"wexec/internal/psh"
	"wexec/internal/runner"
	"wexec/internal/winquote"
)

const version = "1.0.1"

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(64)
	}
	var err error
	switch os.Args[1] {
	case "quote":
		err = cmdQuote(os.Args[2:])
	case "parse":
		err = cmdParse(os.Args[2:])
	case "lint":
		err = cmdLint(os.Args[2:])
	case "run":
		err = cmdRun(os.Args[2:])
	case "doctor":
		err = cmdDoctor(os.Args[2:])
	case "script":
		err = cmdScript(os.Args[2:])
	case "snippet":
		err = cmdSnippet(os.Args[2:])
	case "escapes":
		err = cmdEscapes(os.Args[2:])
	case "-h", "--help", "help":
		usage(os.Stdout)
	case "version", "--version":
		fmt.Println("wexec", version)
	default:
		fmt.Fprintf(os.Stderr, "wexec: unknown subcommand %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(64)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wexec:", err)
		os.Exit(2)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `wexec `+version+` - Windows Execution Contract for AI agents

usage: wexec <command> [flags] [--] argv...

commands
  quote     render argv as the exact command line CreateProcessW would carry
  parse     show the argv a given command line decodes to (CommandLineToArgvW rules)
  lint      pre-flight check of a command string for Windows-breaking POSIX-isms
  run       execute argv with UTF-8 env, split streams, bounded timeout, tree kill
  doctor    probe installed shells, report the recommended one and host risks
  script    emit a .ps1 that runs the requested payload (no nested quoting at all)
  escapes   print the escape/quoting cheat table for cmd, PowerShell and bash
  snippet   print the AGENTS.md / CLAUDE.md block to paste into an agent harness

flags differ per command; run 'wexec <command> -h'.
`)
}

// rest returns the positional arguments after flag parsing. Go's flag package already
// consumes the first "--", so a second one (a harness that always emits "--") is dropped here.
func rest(fs *flag.FlagSet) []string {
	args := fs.Args()
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	return args
}

func cmdQuote(args []string) error {
	fs := flag.NewFlagSet("quote", flag.ContinueOnError)
	verify := fs.Bool("verify", false, "parse the result back and assert it equals the input argv")
	cmd := fs.Bool("cmd", false, "also show the extra caret-escaped form needed inside cmd /c")
	if err := fs.Parse(args); err != nil {
		return err
	}
	argv := rest(fs)
	if len(argv) == 0 {
		return fmt.Errorf("quote: no argv given; try: wexec quote -- git commit -m 'msg'")
	}
	line, err := winquote.Quote(argv)
	if err != nil {
		return err
	}
	fmt.Println(line)
	for i, a := range argv {
		if u := winquote.Unsafe(a); u != "" {
			fmt.Fprintf(os.Stderr, "warning: arg %d contains %q which quotes cannot neutralize for cmd.exe (%q)\n", i, u, u)
		}
	}
	if *verify {
		back, err := winquote.Parse(line)
		if err != nil {
			return err
		}
		if strings.Join(back, "\x00") != strings.Join(argv, "\x00") {
			return fmt.Errorf("round-trip FAILED\n want %#v\n got  %#v", argv, back)
		}
		fmt.Fprintln(os.Stderr, "round-trip OK: the child program receives exactly these arguments")
	}
	if *cmd {
		fmt.Println("cmd /c form:", cmdexe.CaretEscape(line))
	}
	return nil
}

func cmdParse(args []string) error {
	fs := flag.NewFlagSet("parse", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	line := strings.Join(rest(fs), " ")
	if line == "" {
		b, _ := io.ReadAll(os.Stdin)
		line = strings.TrimRight(string(b), "\r\n")
	}
	if line == "" {
		return fmt.Errorf("parse: give a command line, e.g. wexec parse -- 'prog \"a b\" c'")
	}
	argv, err := winquote.Parse(line)
	if err != nil {
		return err
	}
	fmt.Printf("argc = %d\n", len(argv))
	for i, a := range argv {
		fmt.Printf("  argv[%d] = %q\n", i, a)
	}
	return nil
}

func cmdLint(args []string) error {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	shell := fs.String("shell", "powershell", "target shell: cmd | powershell | pwsh | bash | direct")
	jsonOut := fs.Bool("json", false, "machine-readable report")
	all := fs.Bool("all", false, "report every matching rule, not just the first per rule id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmd := strings.Join(rest(fs), " ")
	if cmd == "" {
		b, _ := io.ReadAll(os.Stdin)
		cmd = strings.TrimRight(string(b), "\r\n")
	}
	if cmd == "" {
		return fmt.Errorf("lint: nothing to check")
	}
	rs, err := lint.Load()
	if err != nil {
		return err
	}
	sh := *shell
	if sh == "pwsh" {
		sh = "powershell" // rules describe PowerShell syntax, both flavours
	}
	rep := rs.Check(sh, cmd)
	if !*all && len(rep.Findings) > 6 {
		rep.Findings = rep.Findings[:6]
	}
	if *jsonOut {
		if err := enc(rep); err != nil {
			return err
		}
		// Same exit contract as the human mode: agents branch on it.
		os.Exit(rep.ExitCode())
		return nil
	}
	if len(rep.Findings) == 0 {
		fmt.Printf("clean: no known Windows execution problem for shell=%s\n", *shell)
		return nil
	}
	for _, f := range rep.Findings {
		fmt.Printf("[%s] %s (%s)\n    match: %q at %d\n    why:   %s\n    fix:   %s\n",
			strings.ToUpper(f.Severity), f.Title, f.RuleID, f.Match, f.Offset, f.Why, f.Fix)
		if f.FixExample != "" {
			fmt.Printf("    e.g.:  %s\n", f.FixExample)
		}
	}
	fmt.Printf("\n%d finding(s), worst=%s\n", len(rep.Findings), rep.WorstSeverity)
	os.Exit(rep.ExitCode())
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	shell := fs.String("shell", "", "route through a shell: cmd | powershell | pwsh | bash (default: no shell)")
	dir := fs.String("dir", "", "working directory")
	timeout := fs.Duration("timeout", 120*time.Second, "kill the whole process tree after this")
	jsonOut := fs.Bool("json", false, "emit the result as JSON")
	dry := fs.Bool("dry-run", false, "render the command line without executing")
	utf8 := fs.Bool("utf8", true, "set PYTHONUTF8/PYTHONIOENCODING for the child")
	envList := listFlag{}
	fs.Var(&envList, "env", "KEY=VALUE for the child (repeatable)")
	stdinFile := fs.String("stdin", "", "feed stdin from this file")
	preflight := fs.Bool("preflight", true, "lint the payload first and refuse on 'error' findings")
	if err := fs.Parse(args); err != nil {
		return err
	}
	argv := rest(fs)
	if len(argv) == 0 {
		return fmt.Errorf("run: no command; try: wexec run -- git status --short")
	}
	if *preflight && *shell != "" {
		rs, err := lint.Load()
		if err != nil {
			return err
		}
		sh := *shell
		if sh == "pwsh" {
			sh = "powershell"
		}
		if rep := rs.Check(sh, strings.Join(argv, " ")); rep.WorstSeverity == lint.SevError {
			return fmt.Errorf("refused by pre-flight lint (%d error finding(s)); re-run with --preflight=false to override", len(rep.Findings))
		}
	}
	var stdin string
	if *stdinFile != "" {
		b, err := os.ReadFile(*stdinFile)
		if err != nil {
			return err
		}
		stdin = string(b)
	}
	res, err := runner.Run(runner.Options{
		Argv:    argv,
		Dir:     *dir,
		Env:     map[string]string(envList),
		Stdin:   stdin,
		Timeout: *timeout,
		Shell:   *shell,
		DryRun:  *dry,
		UTF8Env: *utf8,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return enc(res)
	}
	fmt.Fprintf(os.Stderr, "$ %s\n", res.CommandLine)
	if res.Stdout != "" {
		fmt.Print(res.Stdout)
	}
	if res.Stderr != "" {
		fmt.Fprint(os.Stderr, res.Stderr)
	}
	for _, n := range res.Notes {
		fmt.Fprintln(os.Stderr, "note:", n)
	}
	fmt.Fprintf(os.Stderr, "[exit %d, %dms]\n", res.ExitCode, res.DurationMs)
	os.Exit(res.ExitCode)
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "machine-readable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	env := doctor.Probe()
	if *jsonOut {
		return enc(env)
	}
	fmt.Printf("host: %s (isWindows=%v)\n\n", env.GOOS, env.IsWindows)
	for _, s := range env.Shells {
		status := "absent "
		if s.Available {
			status = "found  "
		}
		fmt.Printf("%s %-11s &&=%-5v argvSafe=%-5v posix=%-5v %s\n", status, s.ID, s.ChainOps, s.SafeArgv, s.POSIX, s.Path)
		fmt.Printf("          %s\n", s.Notes)
	}
	fmt.Printf("\nrecommended shell: %s\n  %s\n", env.Recommended, env.Reason)
	fmt.Printf("\nrule of thumb: argv direct > pwsh > .ps1 file > powershell.exe > cmd.exe\n")
	for _, r := range env.Risky {
		fmt.Println("\nRISK:", r)
	}
	return nil
}

func cmdScript(args []string) error {
	fs := flag.NewFlagSet("script", flag.ContinueOnError)
	out := fs.String("out", "", "write here instead of stdout")
	argvFile := fs.Bool("argv-json", false, "read argv as a JSON array from stdin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var argv []string
	if *argvFile {
		if err := json.NewDecoder(os.Stdin).Decode(&argv); err != nil {
			return err
		}
	} else {
		argv = rest(fs)
	}
	if len(argv) == 0 {
		return fmt.Errorf("script: no argv given")
	}
	var b strings.Builder
	b.WriteString("# Requires: $PSNativeCommandArgumentPassing (PowerShell 7.3+) for exact native arg passing.\n")
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	b.WriteString("[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)\n")
	b.WriteString("$ProgressPreference = 'SilentlyContinue'\n")
	b.WriteString("$PSNativeCommandArgumentPassing = 'Windows'\n")
	b.WriteString("$argv = @(\n")
	for _, a := range argv {
		b.WriteString("    " + psh.SingleQuote(a) + "\n")
	}
	b.WriteString(")\n& $argv[0] @argv[1..($argv.Count-1)]\nexit $LASTEXITCODE\n")
	text := b.String()
	if *out != "" {
		// UTF-8 WITHOUT BOM: a BOM breaks the shebang line and confuses git diff.
		if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "wrote %s (UTF-8 no BOM)\nrun: pwsh -NoProfile -NonInteractive -File %s\n", *out, *out)
		return nil
	}
	fmt.Print(text)
	return nil
}

func cmdSnippet(args []string) error {
	fs := flag.NewFlagSet("snippet", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	io.WriteString(os.Stdout, assets.Snippet)
	return nil
}

func cmdEscapes(args []string) error {
	fs := flag.NewFlagSet("escapes", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	io.WriteString(os.Stdout, assets.EscapeTable)
	return nil
}

type listFlag map[string]string

func (l *listFlag) String() string { return fmt.Sprint(map[string]string(*l)) }
func (l *listFlag) Set(v string) error {
	i := strings.IndexByte(v, '=')
	if i <= 0 {
		return fmt.Errorf("want KEY=VALUE, got %q", v)
	}
	if *l == nil {
		*l = listFlag{}
	}
	(*l)[v[:i]] = v[i+1:]
	return nil
}

func enc(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}
