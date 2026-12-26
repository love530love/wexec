# Escape and quoting quick reference

Three parsers are involved on Windows. Nothing about them is shared. Pick the column that
matches the shell you are actually in — the error text you get back is usually a *parser*
error, not a program error.

| Concept | bash / zsh | cmd.exe | PowerShell |
|---|---|---|---|
| Escape character | `\` | `^` | `` ` `` (backtick) |
| Non-interpolating quotes | `'x'` | none — `'` is a **literal** character | `'x'` |
| Interpolating quotes | `"x"` | `%X%` expands everywhere, even in `"` | `"x"` (`$x`, `$(…)`) |
| Literal `"` inside an argument | `\"` or `'…"…'` | `\"` (child parses) or `""` | `\"` or `` `" `` or `""` inside `"` |
| Literal quote inside `'…'` | impossible | n/a | double it: `'it''s'` |
| Statement separator | `;` | `&`, `&&`, `\|\|` | `;` (and `&&`, `\|\|` **only in 7.0+**) |
| Run-if-OK | `&&` | `&&` | `&&` in 7+; `if ($LASTEXITCODE -eq 0) {…}` in 5.1 |
| Command substitution | `$(…)` | `for /f … in ('…')` | `$(…)` |
| Background job | `cmd &` | not available | `Start-Job` / `Start-Process` |
| Discard stdout | `>/dev/null` | `>nul` | `> $null` or `\| Out-Null` |
| Merge stderr | `2>&1` | `2>&1` | `2>&1` (wraps in ErrorRecord) or `*>` for all streams |
| Environment variable | `$X` | `%X%` (`%%X%%` in a `.bat`) | `$env:X` |
| Set for one command | `X=1 cmd` | `set X=1 && cmd` (leaks to session) | `$env:X=1; cmd` |
| Home directory | `~` | `%USERPROFILE%` | `$HOME` / `$env:USERPROFILE` (`~` only in PS providers) |
| Null device | `/dev/null` | `NUL` | `$null` (in-process), `NUL` (native) |
| Path separator | `/` | `\` (`/` is a switch in MS tools) | `\`; `/` works in most APIs |
| Line continuation | `\` at EOL | `^` at EOL (breaks inside `$( )` of args) | `` ` `` at EOL, or end after `\| , =` |
| Comment | `#` | `rem` / `::` | `#` |
| Glob expansion | by shell | by shell for `dir/copy`, **not** for native argv | by shell (`Get-ChildItem`), not for native argv |
| Exit code of last native program | `$?` | `%ERRORLEVEL%` | `$LASTEXITCODE` (`$?` is a boolean!) |

## The two rules that remove most of the table

1. **Prefer argv over a command string.** If the harness can pass `["git","commit","-m",msg]`,
   no shell parser ever sees `msg`, and every row above becomes irrelevant.
2. **If a payload needs shell syntax and contains any data, put it in a file.**
   `pwsh -NoProfile -NonInteractive -File task.ps1` parses once, from a UTF-8 file, with no
   nesting. Nested quoting (`-Command` inside `cmd /c` inside a JSON string) is where agents lose.

## Verified examples

`wexec quote` renders the exact string that reaches the child process:

```console
$ wexec quote --verify -- git commit -m 'fix: handle "quoted" & <angle> tokens'
git commit -m "fix: handle \"quoted\" & <angle> tokens"
round-trip OK: the child program receives exactly these arguments
```

The same argv, hand-written for each shell:

```bat
:: cmd.exe — ^ must escape the operators, % must be doubled in a .bat
git commit -m "fix: handle ^"quoted^" ^& ^<angle^> tokens"
```

```powershell
# PowerShell — single quote, double the inner ' if any; never \" inside '...'
$msg = 'fix: handle "quoted" & <angle> tokens'
git commit -m $msg
```

```bash
# bash / Git Bash — the form everyone remembers
git commit -m 'fix: handle "quoted" & <angle> tokens'
```

## Why `\"` is not enough on Windows

`CreateProcessW` receives one flat string; the *child* splits it. The documented split rules
(`CommandLineToArgvW`) are:

* `2n` backslashes before `"` → `n` backslashes, the quote toggles quoted mode.
* `2n+1` backslashes before `"` → `n` backslashes plus a literal `"`, quoted mode unchanged.
* `n` backslashes not before a quote → `n` backslashes.

So a trailing backslash immediately before a closing quote **eats the quote**:
`"C:\Program Files\x\"` arrives as `C:\Program Files\x"`, and every argument after it collapses
into one. `wexec parse` shows what a child program actually receives — run it whenever the
error text blames the program rather than the parser:

```console
$ wexec parse -- 'prog "C:\Program Files\x\" next arg'
argc = 2
  argv[0] = "prog"
  argv[1] = "C:\\Program Files\\x\" next arg"
```

Three arguments were intended; one arrived. `wexec quote` doubles trailing backslashes so the
quote survives, which `wexec quote --verify` proves:

```console
$ wexec quote --verify -- prog 'C:\Program Files\x\' next arg
prog "C:\Program Files\x\\" next arg
round-trip OK: the child program receives exactly these arguments
```

Note also that a program may use its own parser (`cmd.exe` does; some Java and legacy tools
do), so a command line can be *valid* and still be interpreted differently by the child. The
contract's answer is the same: fewer parsers.
