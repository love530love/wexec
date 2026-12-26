# Security policy

## What this project is, in threat terms

`wexec` takes text produced by a language model and turns it into a process launch on a
Windows host. That is a dangerous shape, so the design constraints are explicit:

- **The tool never executes the command it is asked to quote.** `quote`, `parse`, `lint`,
  `script` and `doctor` are pure analysis, except `script` which writes a file you choose.
- **`wexec run` executes exactly the argv you passed**, with no shell unless `--shell` is
  given, and it prints the rendered command line before launching (`$ ...` on stderr, or
  `commandLine` in `--json`). There is no hidden re-parsing, no eval, no template expansion.
- **No dependencies.** `go.mod` requires nothing outside the standard library, so there is no
  transitive supply chain to audit and the binary can be built from source reproducibly.
- **No network access.** Nothing in this repository opens a socket. The lint ruleset is a
  static JSON file compiled into the binary by `go generate`.

## Deliberate limits

- `lint` is a *safety check for correctness*, not a sandbox and not an approval gate. A rule
  set that never sees your filesystem cannot tell you that `del C:\` is a bad idea. Treat an
  exit code of `0` from `wexec lint` as "no known quoting bug", never as "this command is
  safe to run".
- The regexes are RE2 (linear time), so a hostile command string cannot make the linter hang.
  Command strings longer than a few kilobytes should be rejected by the harness, not linted.
- `wexec run --env KEY=VALUE` writes nothing; the values are only placed in the child's
  environment and are not logged, including in `--json` output.
- `script --out` will overwrite the file you name. It does not create directories and does not
  touch anything else.

## Reporting a vulnerability

Open a [private security advisory](https://github.com/love530love/wexec/security/advisories/new)
rather than a public issue. Include:

1. the exact `wexec` version (`wexec version`) and OS build,
2. the full command line you ran, and the argv you meant,
3. what you expected and what happened.

If the report is "the tool let a model do X", say so plainly: the scope of what `run` may
execute is a policy decision belonging to the harness, and the answer may be a design
discussion rather than a CVE.

## Known non-issues

- Quoting `%VAR%` or `!VAR!` cannot protect them: they are expanded before quote processing on
  the `cmd.exe` path. The tool warns (`Unsafe` detection in `quote`) and the ruleset flags it.
  That is a property of `cmd.exe`, not a bug in this project - use argv instead of `cmd /c`.
- A rule that matches a benign command (false positive) is a bug worth reporting, but it is
  never a security boundary being crossed: `lint` only refuses, and `--preflight=false` is
  documented as the operator override.
