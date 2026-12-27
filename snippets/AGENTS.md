# Windows execution rules (WEC v1)

Paste this block into `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.cursor/rules/windows.mdc`, or
your harness system prompt when the host is Windows. It is the model-facing part of
[docs/SPEC.md](../docs/SPEC.md); the harness-side obligations are in that file, not here.

```markdown
## Host is Windows — execution rules

Shell in use: <SHELL> (<VERSION>). Do not assume another one.

1. Emit commands as an argv list, not a command string, whenever the tool allows it:
   ["git","commit","-m",message] — never git commit -m "<message>".
   Data from files, diffs, or previous output must be its own argv element.
2. No POSIX syntax in native shells. Never use: && or || under Windows PowerShell 5.1,
   /dev/null, ~ or $HOME in arguments, rm -rf, mkdir -p, touch, grep, sed, awk, cat, head,
   tail, which, export, chmod, sudo, wmic, `$(...)` in cmd, backslash line-continuation.
3. Windows equivalents to use instead:
   - null:            > $null   (PowerShell)   |   >nul  (cmd)
   - delete tree:     Remove-Item -LiteralPath $p -Recurse -Force
   - mkdir -p:        New-Item -ItemType Directory -Force -Path $p
   - touch:           New-Item -ItemType File -Force -Path $p
   - grep:            Select-String -Path $p -Pattern 'x'   |   findstr in cmd
   - cat/head/tail:   Get-Content [-TotalCount n] [-Tail n]
   - which:           Get-Command x   |   where.exe x
   - curl/wget:       curl.exe (always with .exe; they are aliases in powershell.exe)
   - wmic:            Get-CimInstance
   - env for one cmd:  $env:X='1'; tool   (cmd: set X=1 && tool)
   - sequence:         ; and if ($LASTEXITCODE -eq 0) { … }  (&& only in pwsh 7+)
4. Quoting:
   - PowerShell: single quotes for literals, '' for an embedded quote. Backtick is the escape
     character, so never use \" to escape inside a PowerShell string.
   - cmd: double quotes only; ' is a literal character; ^ escapes operators; % expands inside
     quotes, so an argument containing % must not go through cmd.
   - Never nest parsers: no cmd /c "pwsh -Command \"…\"". If you need shell features plus
     data, write a UTF-8 .ps1 file and run: pwsh -NoProfile -NonInteractive -File task.ps1
   - Paths: use backslashes for native tools (cl, robocopy, reg, msbuild read / as a switch).
     A trailing backslash before a closing quote escapes the quote — drop it or double it.
5. Invocation flags are mandatory for PowerShell: -NoProfile -NonInteractive
   -ExecutionPolicy Bypass. pwsh's first positional parameter is -File, so always write
   -Command explicitly.
6. Success is the exit code, never stderr text and never $? in PowerShell.
   git, pip, npm and most compilers write to stderr on success.
   Non-zero is NOT failure for: robocopy (0-7), findstr (1 = no match), fc (1 = different),
   git grep (1 = no hit).
7. npm/npx/yarn/pnpm/tsc/eslint are .cmd shims: call npm.cmd, or let the tool resolve PATHEXT.
   `python` may be the Microsoft Store stub (exit 9009): use py -3 or an absolute venv path.
8. Long-running commands must be non-interactive: add -y/--yes, --quiet, set CI=true,
   GIT_TERMINAL_PROMPT=0. Never start a command that can prompt for input or a password.
9. Timeout handling: killing a process does not kill its children — use
   taskkill /PID <pid> /T /F, otherwise the next attempt fails on a held port.
10. If a command fails with a PARSE error (InvalidEndOfLine, UnexpectedToken, "syntax of the
    command is incorrect", "not recognized"), do not re-quote it a second time: switch form
    (argv, or a -File script) or state the missing prerequisite. Two syntax retries maximum.
11. Under Git Bash, a native Windows tool given /flag can return EMPTY output with exit 0, because
    MSYS rewrote the flag into a path. Write //flag, and never read an empty result as "does not
    exist" until one unfiltered control run proves the query can return rows.
12. ${v=x} assigns and then expands; ${v:-x} is the side-effect-free default — relevant whenever a
    variable builds a file name. Do not append & to a command the harness already runs in the
    background: the wrapper waits on its direct child, so it reports completion while the work is
    still running. `python -I` ignores PYTHONIOENCODING (-I implies -E), so re-open sys.stdout to
    UTF-8 inside the script.
```

Replace `<SHELL>` / `<VERSION>` from `wexec doctor --json` output (`recommended`, and the
`chainOps`/`safeArgv`/`posix` flags of that shell).

## Optional: route the shell tool through wexec

If your harness allows a custom shell wrapper, point it at the binary so the rules are enforced
rather than remembered:

```json
{
  "shell": "wexec",
  "args": ["run", "--json", "--timeout", "120s", "--"]
}
```

`wexec run` gives argv-first execution, PATHEXT resolution, UTF-8 child environment, separated
stdout/stderr, real exit codes, and process-tree kill on timeout. `wexec lint --shell <SHELL> --
<command>` is the pre-flight check for harnesses that must keep a string API.
