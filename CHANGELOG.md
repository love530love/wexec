# Changelog

All notable changes. The format follows [Keep a Changelog](https://keepachangelog.com/);
the contract requirements (`docs/SPEC.md` R1–R12) and the lint rule **ids** are part of the
public API - removing or renaming one bumps the major version.

## [Unreleased]

### Added

- `docs/PITFALLS.md` entry 13 gains the second owner of the same symptom: Python text-mode
  writes (`Path.write_text`, `open(p, "w")`) turn `\n` into `os.linesep`, so a one-line edit
  rewrites an LF-tracked file to CRLF while `git diff` still shows one line changed. Docs-only;
  no rule id, contract requirement or binary behaviour changes.
- `docs/PITFALLS.md` entry 26 gains the mirror-image failure: a suite run under `-X utf8` is green
  on a cp1252 host and red on a Windows runner, plus the measured stdout/stderr asymmetry
  (`surrogateescape` raises on CJK, `backslashreplace` does not), so a Chinese error message is safe
  while a Chinese report line is not.
- `docs/PITFALLS.md` entry 26 gains the write-side owner of the same `-I` flag: `open(p, "w")` encodes
  with the locale codepage, so writing Chinese raises `UnicodeEncodeError` from `cp1252.py` while the
  traceback quotes CJK from the script's own source. Docs-only; no rule id, contract requirement or
  binary behaviour changes.

## [1.1.0] - 2026-12-27

### Added

- **Ruleset 1.1.0**: three rules taken from one day of failures on a Git Bash host, each with the
  reproduction measured on that host. `BASH-DEFAULT-SIDE-EFFECT` (`${v=x}` assigns and expands, so
  a file name built from it carried the literal and overwrote a shared artifact), `BG-TRAILING-AMP`
  (a trailing `&` inside a task the harness already runs in the background: the wrapper waits on
  its direct child, exits 0, and the completion notice arrives mid-render), `PYTHON-ISOLATED-ENV`
  (`python -I` implies `-E`, which drops `PYTHONIOENCODING`/`PYTHONUTF8` and leaves stdout on
  cp1252). 35 rules total: 15 error, 16 warn, 4 info.
- `docs/PITFALLS.md` entries 26-29 and five rows in the wrong-recipes table in `docs/RECIPES.md`. Entry 29 is documented as a pitfall rather than a lint rule on purpose: `make cross` after `export GOCACHE=...` fails under MSYS2 make because recipes start in a cleaned environment (probe: `GOCACHE=SENTINEL make` showed `[GOCACHE=[]]`), which no command string can express - it is the harness layer, and flagging every `make` would be noise.

### Changed

- `MSYS-PATHCONV` now fires on a native Windows tool given a single-slash flag in bash
  (`schtasks /query`, `tasklist /fo`, `reg /f`, `icacls /grant`, ...), not only on a `/flag`
  followed by a `C:\` path. The reason is the silent direction: `schtasks /query /fo CSV | grep
  -i comfy` returned empty output with exit 0 on a host holding four matching tasks, and an empty
  result is read as evidence of absence. The fix text now leads with the double-slash form, which
  needs no environment, and asks for a positive control before any "does not exist" conclusion.
- The same pattern no longer matches the literal `MSYS_NO_PATHCONV`, so a command is not flagged
  for naming the workaround, and `fixExample` is `taskkill //PID 1234 //T //F` - a fix example that
  its own rule rejects is not an example. Rule ids are unchanged, so this is a minor release.

## [1.0.2] - 2026-12-27

### Fixed

- `Resolve` rendered the PATHEXT extension as PATHEXT spells it, so on Windows the command line
  and `resolvedPath` in `--json` read `git.EXE`. NTFS lookups are case-insensitive, so the
  extension is now lower-cased and the rendered line reads `git.exe` - the string an agent quotes
  back to a human. Entries are also trimmed, and empty ones skipped.
- `TestDryRunRendersExactCommandLine` asserted a bare `git` as argv[0]. That only holds where
  `Resolve` is a no-op: on the Windows runner the program legitimately becomes
  `C:\Program Files\Git\bin\git.exe` and the test failed. It now uses a program that cannot exist
  on PATH, so it tests rendering rather than lookup, and
  `TestResolveRendersLowercasePathext` covers the Windows resolution separately.

## [1.0.1] - 2026-12-27

### Fixed (found by the first CI run on a real Windows host)

- `run --shell cmd` dropped `argv[0]` before quoting the payload, so the documented form
  `wexec run --shell cmd -- 'exit /b 3'` failed with `winquote: empty argv`. The payload is now
  the whole command line, quoted exactly once: `cmd /c "exit /b 3"`. Re-quoting each argument
  with Win32 rules was also wrong here, because Go would wrap the already-quoted string again and
  `cmd.exe` cannot parse `\"` - guarded by `TestCmdShellSinglePayload`.
- `testdata/gen_list2cmdline.py --check` compared the fixture byte-for-byte, including the
  `source` header that records the interpreter which last regenerated it. On a runner with a
  different CPython minor version (ubuntu-26.04 ships 3.13) it reported a stale fixture even
  though every vector matched. It now compares `vectors` only.
- `scripts/win-smoke.ps1` asserted the hostile string at `argv[2]`; the child receives it at
  `argv[1]` (`argv[0]` is the executable). The oracle now checks `argv[1]` and `argv[2]`
  separately, so a swapped-argument regression is still caught.

### Design decisions

- Rules are data and are embedded at build time, so a harness can consume
  `rules/antipatterns.json` without the binary and the binary stays self-contained.
- No third-party dependencies; single static binary.
- `run` defaults to no shell at all; `--shell` exists for scripts that genuinely need pipeline
  features, and the pre-flight gate applies whenever a shell is involved.

## [1.0.0] - 2026-12-26

First public release of the Windows Execution Contract and its reference implementation.

### Added

- **Contract** `docs/SPEC.md`: requirements R1–R12 covering argv as the API, one parser per
  payload, `CommandLineToArgvW` quoting, `cmd.exe` caret escaping, PowerShell 5.1 vs 7
  behaviour, shell selection order, exit-code truthfulness, UTF-8/encoding, timeouts with tree
  kill, PATH/PATHEXT resolution, destructive-command guards, and a conformance checklist.
- **Quoter** `internal/winquote`: `Quote`/`QuoteArg`/`Parse` implementing the 2n / 2n+1
  backslash rules; stricter than CPython `subprocess.list2cmdline` (newline and tab arguments
  are quoted because the Windows C runtime's tokenizer cannot recover them otherwise).
- **Ruleset** `rules/antipatterns.json`: 32 machine-readable antipatterns (15 error, 13 warn,
  4 info), each with the mechanism (`why`), the replacement (`fix`) and a copyable
  `fixExample`; JSON Schema in `rules/antipatterns.schema.json`.
- **CLI** `cmd/wexec`: `quote`, `parse`, `lint`, `run`, `doctor`, `script`, `snippet`,
  `escapes`, `version`; stable exit-code contract (`lint`: 2 error / 1 warn / 0 clean;
  usage error 64).
- **Runner** `internal/runner`: argv-first execution, `PATHEXT` resolution, split stdout/stderr,
  bounded timeout with whole-tree kill (`CREATE_NEW_PROCESS_GROUP` + `taskkill /F /T` on
  Windows, process group + `kill -pgid` on Unix), UTF-8 environment defaults.
- **Doctor** `internal/doctor`: shell probe and recommendation
  (direct argv > pwsh > powershell 5.1 > cmd) plus host risk flags (`PATHEXT` gaps, Store
  `python.exe` stub, removed `wmic`, missing Git Bash).
- **Docs**: `docs/ESCAPES.md` (bash / cmd / PowerShell escape table), `docs/PITFALLS.md`
  (25 error-text → real-cause → fix entries), `docs/RECIPES.md` (verified transcripts),
  `snippets/AGENTS.md` (pasteable harness block), `adapters/README.md` (Claude Code, AGENTS.md
  harnesses, Cursor, MCP, CI).
- **Tooling**: `Makefile` (`build`, `test`, `generate`, `cross`, `dist`, `windows-check`,
  `smoke`), GitHub Actions (`ci.yml`, `release.yml`), `scripts/win-smoke.ps1` for real-host
  verification, `cmd/argecho` as the argv oracle used by that smoke test.
- **Tests**: 35 golden vectors generated from CPython 3.12 `subprocess.list2cmdline`
  (`testdata/list2cmdline.json`, regenerable via `testdata/gen_list2cmdline.py`), 20 000 random
  round-trips, CLI integration tests asserting the documented outputs and exit codes, and
  `TestEmbeddedRulesUpToDate` to prevent the embedded ruleset drifting from `rules/`.

