# Verified Windows recipes

Every recipe here is the argv form `wexec run` accepts, and every transcript below is
real tool output (only the host paths differ). `wexec run` echoes the exact command line
it launched on stderr as `$ ...`, so you can paste it into another shell and confirm the
result yourself.

## Contents

1. [Git](#git)
2. [File paths with spaces and trailing backslashes](#file-paths-with-spaces-and-trailing-backslashes)
3. [JSON and other quote-hostile payloads](#json-and-other-quote-hostile-payloads)
4. [Environment variables](#environment-variables)
5. [Command-line length](#command-line-length)
6. [Finding the executable you are really running](#finding-the-executable-you-are-really-running)
7. [Pre-flight gate: refusing the classic Windows mistakes](#pre-flight-gate-refusing-the-classic-windows-mistakes)
8. [Multi-step work: a script, not a nested one-liner](#multi-step-work-a-script-not-a-nested-one-liner)
9. [Exit codes that do not mean failure](#exit-codes-that-do-not-mean-failure)
10. [Recipes that are wrong on Windows](#recipes-that-are-wrong-on-windows)

---

## Git

Quote the *value*, never the whole command line, and let the tool render it:

```
$ wexec quote --verify -- git commit -m 'fix: handle "quoted" & <angle> tokens'
git commit -m "fix: handle \"quoted\" & <angle> tokens"
round-trip OK: the child program receives exactly these arguments
```

Other git shapes that survive every shell:

```sh
wexec run -- git log -1 --format=%H%n%s
wexec run -- git -c core.quotePath=false ls-files
wexec run -- git commit -F .git/WEXEC_MSG        # multi-paragraph message: use a file
```

`git commit -m "$(cat msg.txt)"` is a trap on PowerShell 5.1: the subexpression yields an
array of lines and joins them with spaces, silently flattening a multi-paragraph message.
`-F` has no quoting surface at all, which is why the contract prefers it.

## File paths with spaces and trailing backslashes

Paths with spaces are just arguments - no shell needed:

```sh
wexec run -- cmd /c dir "C:\Program Files"
wexec run -- robocopy "C:\src" "C:\dst" /MIR
```

A path ending in a backslash is the case that breaks hand-rolled quoting. The trailing
backslash eats the closing quote, so the argument runs on and swallows the next token:

```
$ wexec parse -- 'prog "C:\Program Files\x\" next arg'
argc = 2
  argv[0] = "prog"
  argv[1] = "C:\\Program Files\\x\" next arg"
```

Three intended arguments arrived as one, and the program blamed `next` as an unknown
flag. The fix is mechanical once the rule is encoded:

```
$ wexec quote --verify -- prog 'C:\Program Files\x\' next arg
prog "C:\Program Files\x\\" next arg
round-trip OK: the child program receives exactly these arguments
```

## JSON and other quote-hostile payloads

Prefer a file. `wexec run --stdin <file>` feeds stdin, and most tools accept `@file`:

```sh
wexec run -- curl.exe -sS -X POST -H "Content-Type: application/json" -d @body.json https://api.internal/x
wexec run -- python -m json.tool            # reads stdin
```

Inline, single-quote the payload for the shell that is parsing it. On PowerShell a
single-quoted string needs `''` per literal quote - `wexec script` emits exactly that:

```
$ wexec script -- git commit -m 'msg with " and &'
```
```powershell
$argv = @(
    'git'
    'commit'
    '-m'
    'msg with " and &'
)
& $argv[0] @argv[1..($argv.Count-1)]
exit $LASTEXITCODE
```

In Python, never concatenate shell text:

```python
os.system(f'git commit -m "{msg}"')              # broken: the shell eats one layer
subprocess.run(["git", "commit", "-m", msg])     # correct: one layer, list2cmdline
```

## Environment variables

Set them on the child process, not in the command line:

```sh
wexec run --env GOOS=windows --env GOARCH=amd64 -- go build ./...
wexec run --env PYTEST_ADDOPTS=-q -- python -m pytest
```

`$env:FOO = "bar"` in PowerShell mutates the *session*: it leaks into every later command
in a persistent shell, and `cmd.exe` children inherit a snapshot you did not intend.
`--env` is per-process and shows up in `--json` results.

## Command-line length

The ceiling is 32,767 characters *of the rendered line* (including the quotes you added),
and `cmd.exe` truncates at 8,191. Quote first, then measure the output:

```sh
wexec quote -- git commit -m $BIG | wc -c        # bash / Git Bash
(wexec quote -- git commit -m $BIG).Length        # PowerShell
```

When it is too long: respond files (`@rsp`, `-File`, `--config`), pass paths instead of
content, or pipe stdin. Do not "trim the message" - that is data loss.

## Finding the executable you are really running

`wexec run` resolves against `PATHEXT`, so `.cmd`/`.bat` shims need no shell at all:

```
$ wexec run --dry-run --json -- npm.cmd ci
```
```json
{
  "form": "argv",
  "commandLine": "npm.cmd ci",
  "exitCode": 0,
  "stdout": "",
  "stderr": "",
  "durationMs": 0,
  "notes": [
    "dry-run: nothing executed"
  ],
  "resolvedPath": "npm.cmd"
}
```

On Windows, `npm` is `npm.cmd`, `python` may be a Microsoft Store stub that exits 9009,
and PowerShell's `where` is `Where-Object`. `wexec doctor` reports what is installed and
which shell to use:

```
$ wexec doctor
recommended shell: direct
  no usable shell detected; launch executables with an argv vector

rule of thumb: argv direct > pwsh > .ps1 file > powershell.exe > cmd.exe
```

## Pre-flight gate: refusing the classic Windows mistakes

`wexec run` lints the payload whenever it routes through a shell and refuses on `error`
findings. Override with `--preflight=false` when you know better:

```
$ wexec run --shell cmd -- rm -rf build
wexec: refused by pre-flight lint (1 error finding(s)); re-run with --preflight=false to override
```

The rule that produced it, with its reasoning and fix, is one call away:

```
$ wexec lint --shell cmd -- 'rm -rf build'; echo "exit=$?"
[ERROR] rm -rf / rmdir -s under PowerShell (RM-RF)
    match: "rm -rf" at 0
    why:   rm is an alias for Remove-Item; `-rf` binds to nothing and errors with a parameter ambiguity, and `-rf` on a path with wildcards can delete the wrong tree once the agent 'fixes' it by hand.
    fix:   Remove-Item -LiteralPath <path> -Recurse -Force. Always -LiteralPath: -Path treats [ ] * ? as wildcards, and bracketed directory names are common in test fixtures.
    e.g.:  Remove-Item -LiteralPath 'C:\tmp\a[1]' -Recurse -Force

1 finding(s), worst=error
exit=2
```

Exit codes are stable for automation: `2` error, `1` warning, `0` clean.

## Multi-step work: a script, not a nested one-liner

Nesting `powershell -Command "cmd /c \"...\""` means the payload passes through two more
parsers. Emit one file and run it:

```sh
wexec script --out .agent-apply.ps1 -- git commit -m "msg"
pwsh -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .agent-apply.ps1
```

The generated preamble forces UTF-8, silences the progress bar (which otherwise writes
ANSI to stderr and looks like corruption), sets `$ErrorActionPreference='Stop'` and
enables `$PSNativeCommandArgumentPassing='Windows'`. If only `powershell.exe` (5.1) is
available, keep the same file - it stays inside one parser - but expect embedded `"` in
native arguments to be lost; add `--%` for those calls.

## Exit codes that do not mean failure

| command | code | meaning |
|---------|------|---------|
| `robocopy` | 0-7 | success (bit flags: 1 copied, 2 extra, 4 mismatch, 8 failed); >=8 is failure |
| `fc` | 0 / 1 | files same / files differ |
| `findstr` | 0 / 1 | found / not found |
| `ping` | 0 / 1 | replied / no reply |
| any `.exe` missing from PATH under cmd | 9009 | not a program error: it is a resolution error |
| `wsl` | 9009-ish / 1 | run from the Windows side, or paths are `/mnt/c/...` |

`wexec run` keeps the child's code as its own, and `--json` reports `timedOut` and
`killed` separately, so a timeout never masquerades as a command failure.

## Recipes that are wrong on Windows

| what a model writes | what actually happens | do this instead |
|---------------------|-----------------------|-----------------|
| `cd app && npm test` | parse error on 5.1; on 7.x it changes session cwd | `wexec run --dir app -- npm test` |
| `export FOO=bar && cmd` | not a command on cmd/PowerShell | `wexec run --env FOO=bar -- cmd` |
| `rm -rf dist` | alias confusion, parameter ambiguity | `Remove-Item -LiteralPath dist -Recurse -Force` |
| `kill $(pgrep node)` | no `pgrep`; kill only the parent | `taskkill /PID <pid> /T /F` |
| `cat file \| find "x"` | `cat`/`find` mean something else here | `Get-Content file \| Select-String x` |
| `echo @text > out.txt` | leading `@` is a cmd redirection quirk; `>` writes UTF-16LE on 5.1 | write the file with the editor API, or `Set-Content -Encoding utf8` |
| `python -c "import x; print('a')"` | nested quotes collapse | `-c` code in a file: `python script.py` |
| `curl -o- https://x \| bash` | `curl` is an alias to `Invoke-WebRequest`; no `bash` on PATH | `curl.exe -o f https://x`, then run `f` explicitly |
| `schtasks /query /fo CSV \| grep x` (Git Bash) | empty output, **exit 0** — MSYS ate `/query`, so "no such task" is a false conclusion | `MSYS2_ARG_CONV_EXCL='*' schtasks //query //fo CSV`, and positive-control the empty result |
| `cmd &` inside a background task | the wrapper waits on its direct child, so it reports completion while `cmd` still writes | submit the foreground form, raise the timeout, verify the artifact stopped growing |
| `cp a "${a=v3}.bak"` | `${a=v3}` assigns then expands, so the name carries the literal and clobbers a file | `${a:-v3}` for a default, and `echo` the path before any variable-built filename |
| `python -I -c "print('中文')"` with `PYTHONIOENCODING=utf-8` | `-I` implies `-E`, so the variable is dropped and stdout is cp1252 → UnicodeEncodeError | wrap `sys.stdout` in the script; keep `-I` for untrusted trees |
| `export GOCACHE=x && make cross` under MSYS2 make | the recipe env is cleaned, so `go.exe` aborts with "build cache is required, but could not be located" | `make GOCACHE="$LOCALAPPDATA/go-build" cross`, or `make -e` |

Full list with causes: [PITFALLS.md](PITFALLS.md). The rules behind it:
[`rules/antipatterns.json`](../rules/antipatterns.json).
