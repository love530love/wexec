// Package runner executes a command the way the Windows Execution Contract requires:
// argv-first, UTF-8, separate streams, bounded time, whole process tree on timeout.
package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"wexec/internal/psh"
	"wexec/internal/winquote"
)

// Options describes one execution.
type Options struct {
	Argv            []string          `json:"argv"`
	Dir             string            `json:"dir,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	Stdin           string            `json:"-"`
	Timeout         time.Duration     `json:"timeoutSeconds,omitempty"`
	Shell           string            `json:"shell,omitempty"` // "", direct | cmd | powershell | pwsh | bash
	DryRun          bool              `json:"dryRun,omitempty"`
	UTF8Env         bool              `json:"utf8Env"`
	ContinueOnError bool              `json:"continueOnError,omitempty"`
}

// Result is what the agent should see: machine-readable, unambiguous.
type Result struct {
	Form         string   `json:"form"`
	CommandLine  string   `json:"commandLine"`
	ExitCode     int      `json:"exitCode"`
	Stdout       string   `json:"stdout"`
	Stderr       string   `json:"stderr"`
	DurationMs   int64    `json:"durationMs"`
	TimedOut     bool     `json:"timedOut,omitempty"`
	Killed       bool     `json:"killed,omitempty"`
	Notes        []string `json:"notes,omitempty"`
	ResolvedPath string   `json:"resolvedPath,omitempty"`
	Err          string   `json:"error,omitempty"`
}

// ErrUsage is returned for invalid options rather than a process failure.
var ErrUsage = errors.New("runner: usage error")

// Run executes (or, with DryRun, only renders) the command.
func Run(o Options) (*Result, error) {
	if len(o.Argv) == 0 {
		return nil, fmt.Errorf("%w: argv required", ErrUsage)
	}
	argv := o.Argv
	var notes []string

	switch o.Shell {
	case "", "direct":
		// Preferred: no shell, the child parses argv under the documented rules.
	case "cmd":
		// The payload is a command line handed to cmd.exe's own parser, so it must NOT be
		// re-quoted with Win32 argv rules: Go would wrap the already-quoted string again and
		// cmd.exe cannot parse the resulting \" escapes. One payload, one parser.
		argv = []string{"cmd", "/c", strings.Join(argv, " ")}
		notes = append(notes, "routed through cmd.exe: its own parser runs first; avoid unless a built-in is required")
	case "powershell":
		argv = psh.InvokeArgs(psh.Desktop, joinForShell(argv))
		notes = append(notes, "routed through Windows PowerShell 5.1: embedded quotes may be lost; consider -File scripts")
	case "pwsh":
		argv = psh.InvokeArgs(psh.Core, joinForShell(argv))
		notes = append(notes, "routed through PowerShell 7 with $PSNativeCommandArgumentPassing=Windows")
	case "bash":
		argv = []string{"bash", "-lc", joinForShell(argv)}
		notes = append(notes, "routed through bash: POSIX quoting applies; on Git Bash MSYS path conversion is active")
	default:
		return nil, fmt.Errorf("%w: unknown shell %q", ErrUsage, o.Shell)
	}

	resolved := Resolve(argv[0])
	argv[0] = resolved
	line, err := winquote.Quote(argv)
	if err != nil {
		return nil, err
	}
	res := &Result{Form: formOf(o.Shell), CommandLine: line, Notes: notes, ResolvedPath: resolved}

	if o.DryRun {
		res.ExitCode = 0
		res.Notes = append(res.Notes, "dry-run: nothing executed")
		return res, nil
	}

	env := os.Environ()
	if o.UTF8Env {
		env = mergeEnv(env, utf8Defaults())
	}
	env = mergeEnv(env, o.Env)

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = o.Dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(o.Stdin)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	setGroup(cmd)

	start := time.Now()
	if err := cmd.Start(); err != nil {
		res.ExitCode = exitCodeFromError(err)
		res.Stdout, res.Stderr = out.String(), errb.String()
		res.DurationMs = time.Since(start).Milliseconds()
		res.Err = err.Error()
		return res, nil
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	if o.Timeout > 0 {
		t := time.NewTimer(o.Timeout)
		defer t.Stop()
		select {
		case err := <-done:
			finish(res, cmd, err, out, errb, start)
		case <-t.C:
			killTree(cmd)
			res.TimedOut = true
			res.Killed = true
			err := <-done
			finish(res, cmd, err, out, errb, start)
			res.Notes = append(res.Notes, fmt.Sprintf(
				"timed out after %s: the whole process tree was killed (killing only the parent leaves dev servers holding the port)", o.Timeout))
		}
		return res, nil
	}
	err = <-done
	finish(res, cmd, err, out, errb, start)
	return res, nil
}

func finish(res *Result, cmd *exec.Cmd, waitErr error, out, errb bytes.Buffer, start time.Time) {
	res.Stdout, res.Stderr = out.String(), errb.String()
	res.DurationMs = time.Since(start).Milliseconds()
	res.ExitCode = cmdExitCode(cmd, waitErr)
	if waitErr != nil && res.ExitCode == 0 {
		res.ExitCode = 1
	}
	if waitErr != nil {
		res.Err = waitErr.Error()
	}
}

// Resolve maps a bare command name to a real file, honouring PATHEXT so that
// npm.cmd / npx.cmd / yarn.cmd work without forcing a shell.
// Resolve applies the Windows PATHEXT search that CreateProcessW does not: it turns a bare
// program name into the absolute path that will actually run, so `npm` becomes npm.cmd rather
// than failing with "not a valid Win32 application". The directory part of the result is copied
// verbatim from PATH, so its letter casing belongs to the host; only the extension is normalised.
// On non-Windows hosts it is a no-op, and a name that already has an extension or a separator is
// returned untouched.
func Resolve(name string) string {
	if runtime.GOOS != "windows" {
		return name
	}
	if strings.ContainsAny(name, `/\`) {
		return name
	}
	if filepath.Ext(name) != "" {
		return name
	}
	pathExt := os.Getenv("PATHEXT")
	if pathExt == "" {
		pathExt = ".COM;.EXE;.BAT;.CMD"
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		for _, ext := range strings.Split(pathExt, ";") {
			ext = strings.TrimSpace(ext)
			if ext == "" {
				continue
			}
			// PATHEXT ships uppercase (.COM;.EXE;.BAT;...) but the files on disk are conventionally
			// lowercase. NTFS lookups are case-insensitive, so lowering the extension is free and it
			// keeps the rendered command line reading `git.exe` instead of `git.EXE` - the string an
			// agent quotes back to a human.
			cand := filepath.Join(dir, name+strings.ToLower(strings.TrimPrefix(ext, ";")))
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	return name
}

// ParseEnv accepts KEY=VALUE pairs from the CLI.
func ParseEnv(kv []string) (map[string]string, error) {
	if len(kv) == 0 {
		return nil, nil
	}
	m := make(map[string]string, len(kv))
	for _, s := range kv {
		i := strings.IndexByte(s, '=')
		if i <= 0 {
			return nil, fmt.Errorf("%w: --env expects KEY=VALUE, got %q", ErrUsage, s)
		}
		m[s[:i]] = s[i+1:]
	}
	return m, nil
}

func utf8Defaults() map[string]string {
	return map[string]string{
		"PYTHONUTF8":       "1",
		"PYTHONIOENCODING": "utf-8",
		// LC_ALL is deliberately not set: "C.UTF-8" is not a valid Win32 locale and
		// makes some native tools warn on stderr, which agents read as a failure.
	}
}

func mergeEnv(base []string, over map[string]string) []string {
	if len(over) == 0 {
		return base
	}
	idx := map[string]int{}
	out := make([]string, len(base))
	copy(out, base)
	for i, kv := range base {
		if j := strings.IndexByte(kv, '='); j > 0 {
			idx[strings.ToUpper(kv[:j])] = i
		}
	}
	for k, v := range over {
		if i, ok := idx[strings.ToUpper(k)]; ok {
			out[i] = k + "=" + v
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

func joinForShell(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i], _ = winquote.QuoteArg(a)
	}
	return strings.Join(parts, " ")
}

func formOf(shell string) string {
	if shell == "" || shell == "direct" {
		return "argv"
	}
	return "shell:" + shell
}

func cmdExitCode(cmd *exec.Cmd, err error) int {
	if cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode()
	}
	return exitCodeFromError(err)
}

func exitCodeFromError(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ProcessState != nil {
		return ee.ProcessState.ExitCode()
	}
	var se syscall.Errno
	if errors.As(err, &se) {
		switch se {
		case syscall.ENOENT:
			return 127
		case syscall.EACCES:
			return 126
		}
	}
	if err != nil {
		return 1
	}
	return 0
}
