# WEC — Windows Execution Contract for AI Agents

[![ci](https://github.com/love530love/wexec/actions/workflows/ci.yml/badge.svg)](https://github.com/love530love/wexec/actions/workflows/ci.yml)
[![license: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![release](https://img.shields.io/github/v/release/love530love/wexec)](https://github.com/love530love/wexec/releases)

**Every agent hits the same wall on Windows: `cmd1 && cmd2` fails, quotes vanish, paths split,
`grep` does not exist, exit codes lie. This repo turns that into a written contract plus a
tool that enforces it.**

Spec: [`docs/SPEC.md`](docs/SPEC.md) · Rules: [`rules/antipatterns.json`](rules/antipatterns.json) ·
Cheat sheet: [`docs/ESCAPES.md`](docs/ESCAPES.md) · Pitfalls: [`docs/PITFALLS.md`](docs/PITFALLS.md) ·
Recipes: [`docs/RECIPES.md`](docs/RECIPES.md) · Harness block: [`snippets/AGENTS.md`](snippets/AGENTS.md) ·
Adapters: [`adapters/README.md`](adapters/README.md)

```console
$ wexec lint --shell powershell -- 'git add . && git commit -m "x" > /dev/null'
[ERROR] Embedded double quotes passed to a native program (PS-NATIVE-QUOTES)
    match: "git add . && git commit -m \"x\"" at 0
    why:   Legacy $PSNativeCommandArgumentPassing (all of 5.1, and 7.x < 7.3) drops embedded " characters, so `-m "fix \"x\""` arrives mangled. This is the most-reported quoting bug.
    fix:   Put the value in a variable built with a single-quoted literal, or write a .ps1 and pass -File, or use wexec run which quotes with the CommandLineToArgvW rules.
    e.g.:  $msg = 'fix: "x"'; git commit -m $msg
[ERROR] && / || in Windows PowerShell 5.1 (PS51-CHAIN)
    match: "&&" at 10
    why:   Pipeline chain operators were added in PowerShell 7.0. In 5.1 `a && b` is a parse error (ParserError: InvalidEndOfLine), which agents then 'fix' by retrying up to several times.
    fix:   Use a script file: `if ($LASTEXITCODE -eq 0) { b }`, or target pwsh, or emit an argv vector per command and let the runner sequence them.
    e.g.:  wexec run -- git status; wexec run -- git push
[ERROR] > /dev/null under a Windows native shell (SH-REDIRECT-DEVNULL)
    match: "> /dev/null" at 31
    why:   /dev/null does not exist on Windows; `> /dev/null` creates a file named `dev` inside a folder, or errors. In PowerShell it also throws because of the leading slash path.
    fix:   cmd: `>nul 2>&1`. PowerShell: `| Out-Null` or `> $null`.
    e.g.:  git status > $null 2>&1

3 finding(s), worst=error
$ echo $?
2
```

One command line, three independent contract violations, each with the mechanism and a
working replacement. That is what turns a five-retry loop into one corrected call.

## Why agents fail on Windows (and why retrying does not help)

`CreateProcessW` takes **one flat string**. The shell does not split arguments — the *child
program* does, using a convention that is not enforced. On top of that, `cmd.exe` re-parses the
line first, and PowerShell 5.1/7 disagree with each other about `&&`, quote passing, and
encoding. So a model trained mostly on bash must be correct across **two or three parsers at
once**, and the error text it gets back (`is not recognized`, `InvalidEndOfLine`, `Cannot bind
argument`) never says "your quoting layer is wrong". The agent then re-quotes the same payload —
the one action that cannot fix a parser mismatch — and the task takes 3–5× longer.

Four root causes, all documented with the exact mechanism in [`docs/SPEC.md` §1](docs/SPEC.md):

| # | Cause | What it costs |
|---|---|---|
| 1 | Argument parsing is deferred to the child; each shell adds another parse | silent argument loss |
| 2 | The executing shell is invisible to the model | "correct" syntax that never parses |
| 3 | Failure text is not attributed (9009, OEM codepage, `.cmd` shims, Store stub) | endless retries |
| 4 | Encoding and line endings are implicit | mojibake read as a failed command |

## The contract in three lines

1. **argv is the API.** A harness on Windows must accept `["git","commit","-m",msg]`, never a
   string it has to re-quote. Data never becomes syntax.
2. **One parse per payload.** No `cmd /c "pwsh -Command \"…\""`. Needs shell features and
   carries data? Write a UTF-8 `.ps1` and run `pwsh -NoProfile -NonInteractive -File`.
3. **Exit code is the only truth.** Never `$?`, never stderr text; `robocopy` 0–7 is success;
   timeout must kill the process **tree**.

## wexec — reference implementation

Single static Go binary, no dependencies.

| command | what it does |
|---|---|
| `wexec quote --verify -- argv…` | render the exact `CreateProcessW` string and prove it round-trips |
| `wexec parse -- 'cmdline'` | show what the child program actually receives |
| `wexec lint --shell S -- 'cmd'` | pre-flight POSIX-ism detector, exit 2 on errors |
| `wexec run -- argv…` | argv-first execution: PATHEXT resolution, UTF-8 env, split streams, tree kill |
| `wexec doctor --json` | which shells exist, which to use, and host risks |
| `wexec script --out task.ps1 -- argv…` | emit a `.ps1` instead of a quoted one-liner |
| `wexec snippet` / `wexec escapes` | print the pasteable harness block and cheat table |

```console
$ wexec quote --verify -- git commit -m 'fix: handle "quoted" & <angle> tokens'
git commit -m "fix: handle \"quoted\" & <angle> tokens"
round-trip OK: the child program receives exactly these arguments

$ wexec parse -- 'prog "C:\Program Files\x\" next arg'
argc = 2
  argv[0] = "prog"
  argv[1] = "C:\\Program Files\\x\" next arg"     # three args intended, one arrived
```

### Install

Grab `wexec-windows-amd64.exe` from [releases](https://github.com/love530love/wexec/releases)
(each release carries `SHA256SUMS.txt`), or build it:

```console
go build -o wexec ./cmd/wexec          # or: make build
GOOS=windows GOARCH=amd64 go build -o dist/wexec-windows-amd64.exe ./cmd/wexec
```

Clone:

```console
git clone https://github.com/love530love/wexec.git && cd wexec && make build
```

### Wire it into an agent

Put [`snippets/AGENTS.md`](snippets/AGENTS.md) in `AGENTS.md` / `CLAUDE.md` / `.cursor/rules`,
or route the shell tool through the binary so the rules are enforced instead of remembered:

```json
{ "shell": "wexec", "args": ["run", "--json", "--timeout", "120s", "--"] }
```

Per-harness wiring (Claude Code, Codex, Cursor, generic MCP): [`adapters/README.md`](adapters/README.md).

## Conformance and tests

The quoter is verified against **35 golden vectors rendered by CPython 3.12
`subprocess.list2cmdline`** (a second, independent implementation of the same convention —
regenerate them with `python3 testdata/gen_list2cmdline.py`), plus 20 000 random round-trips
over the full backslash/quote/metacharacter space. The whole CLI is covered by integration
tests that assert the documented outputs and exit codes, and `scripts/win-smoke.ps1` repeats
the claims on a real Windows host — including the one thing no Linux test can prove: that a
child process receives a hostile argument byte-for-byte (`cmd/argecho` is the oracle).

```console
make test        # go test ./...   (7 packages with tests, no network, no Windows required)
make cross       # builds windows/amd64, windows/arm64, linux/amd64, linux/arm64, darwin/arm64
```

Rules are data, not code: `rules/antipatterns.json` (35 rules with `why` + `fix` +
`fixExample`) can be consumed directly by any harness, no binary needed.
`TestEmbeddedRulesUpToDate` fails CI if the embedded copy drifts from that file.

## Repository map

```
docs/SPEC.md              normative contract (R1–R12, conformance checklist)
docs/ESCAPES.md           bash / cmd / PowerShell escape table
docs/PITFALLS.md          29 error text -> real cause -> verified fix
docs/RECIPES.md           verified transcripts: git, paths, JSON, env, exit codes
rules/antipatterns.json   machine-readable lint rules (the reusable artifact)
rules/antipatterns.schema.json  schema for the above
snippets/AGENTS.md        pasteable model-facing block
adapters/README.md        wiring per harness (Claude Code, AGENTS.md, Cursor, MCP)
cmd/wexec                 the CLI
cmd/argecho               argv oracle used by the Windows smoke test
internal/                 winquote, cmdexe, psh, lint, doctor, runner
testdata/                 golden vectors cross-checked against CPython
scripts/win-smoke.ps1     real-host verification (CI's windows job)
.github/workflows/        ci.yml, release.yml
```

## Status

v1.1.0 — contract frozen for R1–R12 (WEC v1); ruleset and tooling active. The correctness of the
contract is host-independent on purpose: the rules are data and the algorithms are pure, so
Linux CI proves them, and the `windows` job in `.github/workflows/ci.yml` only confirms the
Win32 layer on a real host (`scripts/win-smoke.ps1`: PATHEXT, `.cmd` shims, tree kill,
codepage). If you fork this, you can delete that job and still have a verified quoter, linter
and spec.

## License

MIT. Sources: `CommandLineToArgvW`, `about_Parsing` / `$PSNativeCommandArgumentPassing`,
*Differences between Windows PowerShell 5.1 and PowerShell 7.x* (Microsoft Learn), CPython
`subprocess.list2cmdline`, and real agent issue reports (cline/cline#7587,
anthropics/claude-code#3461, PowerShell/PowerShell#18694).
