# WEC v1 — Windows Execution Contract for AI Agents

Version 1.0.0. Status: normative.
Scope: any agent, harness, or MCP server that runs commands on Microsoft Windows.

The contract exists because Windows command failures are almost never a knowledge problem.
They are an *architecture* problem: `CreateProcessW` takes one flat string and the child
program splits it, so a model that reasons in POSIX syntax and emits strings will lose
arguments, split commands, or inject operators — and the error text it gets back
(`InvalidEndOfLine`, `is not recognized`, `Cannot bind argument`) does not explain that.

Keywords **MUST**, **MUST NOT**, **SHOULD**, **MAY** are used as in RFC 2119.

---

## 0. Definitions

* **argv** — an ordered vector of literal strings: `["git","commit","-m","msg"]`.
* **command string** — text handed to a shell for parsing: `git commit -m "msg"`.
* **payload** — an agent's intended action, expressed as argv plus zero or more shell features.
* **harness** — the component that turns a payload into a process (CLI tool, MCP server, IDE agent).
* **shell layer** — an interpreter that parses before the child does: `cmd.exe`,
  `powershell.exe`, `pwsh.exe`, `bash.exe` (Git Bash/MSYS), `wsl.exe`.

## 1. Root causes (informative)

Four independent causes produce nearly all observed agent failures. Every rule below attacks
one of them.

1. **Parsing is deferred to the child.** There is no OS-enforced argument syntax. Each shell
   layer adds another parse, so N layers mean N escaping regimes, and quoting must be correct
   at every level simultaneously.
2. **Shell choice is invisible to the model.** The same string is a syntax error in Windows
   PowerShell 5.1, valid in PowerShell 7, and a literal in cmd. Agents write `cmd1 && cmd2`
   because it is correct *somewhere*, and then cannot tell from the error which shell ran it.
3. **Failure text is not attributed.** Exit code 9009 (command not found), `is not recognized`,
   and "The syntax of the command is incorrect" all look like the program failed, so the agent
   retries with different quoting instead of different syntax or a different shell.
4. **Encoding and line endings are implicit.** Console output uses the OEM codepage
   (cp936 on zh-CN), 5.1 redirection writes UTF-16LE, files land CRLF. Agents decode as UTF-8,
   see mojibake, and conclude their command was wrong.

## 2. Layer rules

### R1 — argv is the canonical form
A harness **MUST** accept and represent a command as argv, **MUST** encode it with the
`CommandLineToArgvW` rules (§4.1) when a flat string is unavoidable, and **MUST NOT** ask the
model to produce that string.

A harness that only accepts a command string **MUST** expose a shell-less mode before it
exposes a shell mode.

*Rationale:* every layer removed is a layer the model cannot get wrong. This single rule
eliminates the trailing-backslash, embedded-quote, and `&`-injection classes entirely.

### R2 — One parse per payload
Text **MUST** cross at most one parser. **MUST NOT** nest: `cmd /c "pwsh -Command \"…\""`, or a
JSON string containing a shell string containing a PowerShell string containing a quoted path.

**MUST** use `-File` (PowerShell) / a temp script / stdin for any payload that (a) contains a
double quote, (b) contains more than three statements, or (c) contains a literal newline.

### R3 — Choose the shell by policy, not by default
A harness **MUST** declare which shell executes a command and **MUST** surface it back in the
result. Preference order, highest first:

| # | Form | Use for | Contract guarantees |
|---|---|---|---|
| 1 | direct argv (no shell) | every executable invocation | quoting exact; no injection surface |
| 2 | `pwsh -NoProfile -NonInteractive -File x.ps1` | multi-statement logic, data + shell features | one parse pass, UTF-8, reviewable text |
| 3 | `pwsh -NoProfile -NonInteractive -Command …` | one short pipeline, globs, `&&` | 7.3+ preserves embedded quotes |
| 4 | `powershell -NoProfile -NonInteractive -Command …` | hosts without pwsh | **no `&&`/`||`**; legacy arg passing |
| 5 | `cmd /c` | built-ins only (`dir`, `copy`, `where`) | quote-stripping rule applies |
| — | Git Bash / WSL | POSIX toolchains (`make`, autoconf, shell scripts) | must be an explicit, stated choice |

### R4 — `-NoProfile -NonInteractive` are mandatory for PowerShell
Both flavours **MUST** be invoked with `-NoProfile -NonInteractive -ExecutionPolicy Bypass`.
Profiles print banners, redefine aliases, and can prompt; `--%`/stop-parsing and `-File` avoid
the rest. `pwsh <arg>` **MUST** be written `pwsh -Command <arg>` or `pwsh -File <path>`: in
PowerShell 7 the first positional parameter is `-File`, not `-Command`.

### R5 — Never launch through a shell to reach a `.bat`/`.cmd` shim
`npm`, `npx`, `yarn`, `pnpm`, `tsc`, `eslint`, `vue`, `ng` are `.cmd` shims, not `.exe`.
A harness **MUST** resolve `PATHEXT` itself (as `wexec run` does) rather than fall back to
`shell:true` / `cmd /c`, which reintroduces R2.

## 3. Data rules

### R6 — Treat every dynamic value as data, never as syntax
Values from files, user input, git output, or model memory **MUST** arrive as a single argv
element. **MUST NOT** be interpolated into a command string, including into a quoted region.

### R7 — Operators that must never appear unquoted in a command string
`&` `|` `<` `>` `^` `(` `)` `!` (delayed expansion) in cmd; `;` `|` `` ` `` `$` `@` `&` `>` in
PowerShell; `(` `)` `!` `<` `>` in bash extglob/history. If the payload cannot avoid them, the
payload belongs in a file (R2).

### R8 — `%` and `!` are unfixable by quoting
`%VAR%` expands **inside** double quotes in cmd, and `!VAR!` expands when delayed expansion is
on. An argument containing `%` **MUST NOT** be routed through cmd.exe at all. In `.bat` files
`%` **MUST** be doubled.

### R9 — Paths
* **MUST** be absolute or explicitly CWD-relative; the harness **MUST NOT** silently change
  directory between steps of one task.
* Native MS tools (`cl`, `robocopy`, `reg`, `schtasks`, `msbuild`) treat a leading `/` as a
  switch: **MUST** use `\` for path arguments there. `/` is fine in JSON, PowerShell cmdlets,
  and POSIX subsystems.
* **SHOULD** avoid a trailing `\` before a closing quote (R10). **SHOULD** use `\\?\` prefixed
  absolute paths when touching deep `node_modules` trees, and **MUST** report `MAX_PATH`
  failures as an environment problem, not a syntax problem.

### R10 — Backslash/quote encoding when a flat string is required
**MUST** implement, exactly:

```
for each argument:
    if argument is empty: emit ""
    else:
        emit "
        for each char c:
            if c == '\': run++                       # count consecutive backslashes
            elif c == '"': emit "\" * (2*run + 1); emit '"'; run = 0
            else:          emit "\" * run; run = 0; emit c
        emit "\" * (2*run)                           # trailing backslashes are doubled
        emit "
```

Test vectors: `testdata/list2cmdline.json` (35 cases generated from CPython 3.12
`subprocess.list2cmdline`, verified by round-trip). Deviations from CPython are intentional and
documented: newline-triggered quoting (§4.3), cmd-metacharacter-triggered quoting.

### R11 — Encoding
* Harness **MUST** decode child stdout/stderr as UTF-8 only if it made the child emit UTF-8,
  by setting the child's environment (`PYTHONUTF8=1`, `PYTHONIOENCODING=utf-8`) and/or prefixing
  `[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false)` (see `psh.Preamble`).
* `chcp 65001` **SHOULD NOT** be used as the primary mechanism: it changes the console codepage
  for legacy tools and has broken non-PowerShell hosts.
* Files written by a harness **MUST** be UTF-8 without BOM (`utf8NoBOM` in PS 7; `Out-File` in
  5.1 writes UTF-16LE and is therefore **MUST NOT** be used for tool-consumed files).
* **MUST** ship `.gitattributes` with `* text=auto eol=lf` for scripts, and **MUST NOT** rely on
  `core.autocrlf`.

### R12 — Streams, exit codes, timeouts
* stdout and stderr **MUST** be captured separately and **MUST NOT** be merged by the harness.
* Failure **MUST** be decided by exit code only. In PowerShell, **MUST** read `$LASTEXITCODE`
  for native programs; `$?` **MUST NOT** be used as an exit code (5.1 sets it `$false` when a
  native program writes to stderr — which `git`, `pip`, and most compilers do on success).
* Non-zero-is-not-failure allowlist **MUST** exist for: `robocopy` (0–7 success), `findstr` (1
  = no match), `fc` (1 = different), `git grep` (1 = no hit), `tasklist /FI` (1).
* Timeout **MUST** kill the **whole process tree** (`taskkill /PID <pid> /T /F`, or a job
  object). Killing the direct child leaves dev servers holding ports, which the agent then
  misdiagnoses as a bad command. Timeout **MUST** be reported as `timedOut`, distinctly from
  failure.
* A command **MUST NOT** be able to block forever on stdin: harness **MUST** supply a closed or
  empty stdin by default, and **MUST** treat an interactive prompt as a policy failure — retry
  with `-y`, `--quiet`, `CI=true`, `GIT_TERMINAL_PROMPT=0`, not by waiting.

## 4. Model-facing rules (what goes in AGENTS.md)

### 4.1 The model never writes a command line for Windows
The tool interface **MUST** take `argv: string[]` (+ optional `shell`, `cwd`, `env`,
`timeoutMs`). **MUST NOT** take `command: string` on Windows hosts. If a string API is forced,
the harness **MUST** run the §5 pre-flight checks before execution.

### 4.2 Shell is declared per session
The system prompt **MUST** state which shell executes commands, its version, and the three
facts that differ: `&&` support, quote handling, and the null device.

### 4.3 Known-lossy constructs **MUST NOT** be emitted
| Emitted | Instead |
|---|---|
| `cmd1 && cmd2` under 5.1 | two tool calls, or `if ($LASTEXITCODE -eq 0) { cmd2 }` |
| `> /dev/null` | `> $null` (PS) / `>nul` (cmd) / `Out-Null` |
| `rm -rf`, `mkdir -p`, `touch` | `Remove-Item -LiteralPath -Recurse -Force`, `New-Item -ItemType Directory -Force`, `New-Item -ItemType File -Force` |
| `grep`, `sed`, `awk`, `cat`, `which` | `Select-String`, `-replace`/`switch`, `Get-Content`, `Get-Command` |
| `curl`, `wget` under 5.1 | `curl.exe` (unambiguous), or `Invoke-WebRequest -UseBasicParsing` |
| `$(cmd)` under cmd | a script file, or `for /f` |
| `~` / `$HOME` in native args | `$env:USERPROFILE` expanded by the harness before exec |
| `\` line continuation | `` ` `` (PS) or send argv |
| `wmic …` | `Get-CimInstance …` (wmic is removed in Windows 11 24H2+) |
| `python` | probe first; the `WindowsApps\python.exe` stub exits 9009 non-interactively |
| `sudo …` | report the elevation requirement; do not attempt it |

### 4.4 Retry policy
* **MUST** classify the failure before retrying: `parse-error`, `not-found`, `exit-nonzero`,
  `timed-out`, `encoding`, `permission`.
* **MUST NOT** retry a `parse-error` by re-quoting the same payload more than once; switch form
  (argv → `-File` script) instead.
* **SHOULD** stop after two syntax retries and report the environment prerequisite.

## 5. Pre-flight checks a harness MUST run

1. Reject `&&` / `||` when the target is Windows PowerShell 5.1 (`PS51-CHAIN`).
2. Reject any embedded `"` in a native-program argument when the target is 5.1
   (`PS-NATIVE-QUOTES`) — rewrite as a script or route argv.
3. Reject `/dev/null`, `~`, POSIX-only tools, `rm -rf`, `mkdir -p`, `sudo`, `wmic` for the
   active shell.
4. Report `%` in an argument that would traverse cmd.exe (`winquote.Unsafe`).
5. Verify the encoded command line round-trips back to the requested argv
   (`wexec quote --verify`); refuse to run otherwise.
6. Confirm the interpreter exists (`wexec doctor`) before the first command of a session, and
   cache the decision for the session.

All six are implemented as machine-readable rules in `rules/antipatterns.json` (32 rules,
each with `id`, `shells`, `severity`, `why`, `fix`, `fixExample`) so a harness can lint without
shipping a binary.

## 6. Non-goals

The contract does not decide whether an agent *may* run a command (that is permission policy),
and it does not standardise PowerShell style or script layout beyond what execution safety needs.

## 7. Conformance

A tool is WEC-conformant when:
* [x] it accepts argv and encodes per R10 with 100% round-trip on `testdata/list2cmdline.json`
      (`go test ./internal/winquote/`);
* [x] it declares the shell in results (R3);
* [x] it captures streams separately and decides failure on exit code only (R12);
* [x] it kills process trees on timeout (R12);
* [x] it forces UTF-8 in the child (R11);
* [x] it runs the §5 pre-flight checks and surfaces `why` + `fix` in its error text.

`wexec` is the reference implementation: `quote`, `parse`, `lint`, `run`, `doctor`, `script`.

## Further reading (normative sources)

* `CommandLineToArgvW`, Microsoft Learn — the backslash/quote rules quoted in §3 R10.
* `about_Parsing` and `$PSNativeCommandArgumentPassing`, Microsoft Learn — Legacy vs Standard vs Windows native arg passing.
* *Differences between Windows PowerShell 5.1 and PowerShell 7.x*, Microsoft Learn — `-File` first positional parameter, removed WMI v1 cmdlets, `$OutputEncoding` change, `$?`/stderr fixes.
* `subprocess.list2cmdline` (CPython) — cross-implementation golden vectors.
* Issue reports on quoting failures in real agents: cline/cline#7587 (cmd.exe quote escaping), anthropics/claude-code#3461 (shell selection), PowerShell/PowerShell#18694 (native argument passing default).
