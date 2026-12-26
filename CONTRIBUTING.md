# Contributing

This project is a contract plus a reference implementation. Both have to stay trustworthy,
so the bar for a change is "the claim in the docs is reproducible on the reader's machine".

## Ground rules

1. **No unverifiable claims.** Every command output in `README.md`, `docs/`, and
   `snippets/AGENTS.md` must be pasted from a real run. Run it, paste it, keep the exit code.
2. **Rules are data.** New detection goes into `rules/antipatterns.json`, not into Go code.
   After editing, run `go generate ./internal/lint/` (or `make generate`).
   `TestEmbeddedRulesUpToDate` fails if you forget.
3. **No dependencies.** The value of this tool is that any harness can vendor or copy it.
   Keep `go.mod` free of requires; if a change needs a dependency, argue for it in the PR.
4. **Cross-platform tests.** CI runs on Linux. Windows-specific behaviour must be covered by
   a pure-Go unit test (algorithm) plus `GOOS=windows go build ./...` (compilation), and by
   `scripts/win-smoke.ps1` for the runtime part.

## Adding or changing a lint rule

Edit `rules/antipatterns.json`; the schema is `rules/antipatterns.schema.json`.

```json
{
  "id": "UPPERCASE-KEBAB",
  "title": "What breaks, in one line",
  "shells": ["cmd", "powershell"],
  "pattern": "RE2 regex, applied to the command string",
  "severity": "error",
  "why": "The mechanism, not the symptom - a model that knows why stops re-quoting blindly.",
  "fix": "Imperative replacement instruction.",
  "fixExample": "one copyable command that is correct on Windows"
}
```

Requirements, enforced by the schema and `TestRulesetLoads`:

- `pattern` must compile with Go's `regexp` (RE2). **No lookahead/lookbehind** - RE2 rejects
  `(?!`/`(?=`, so express the same thing with `\b` and alternation.
- `id` is stable forever: harnesses branch on it. Never rename a shipped id; add a new rule
  and keep the old one, or bump the ruleset version and document the removal.
- `severity` is `error` only for things that *will* fail or corrupt data. `error` blocks the
  pre-flight gate, so over-using it trains users to pass `--preflight=false`.
- `why` >= 20 characters and must name the mechanism (`ParserError: InvalidEndOfLine`,
  `$PSNativeCommandArgumentPassing`, `9009`, ...).
- Add a case to `TestCheckDetectsKnownAntipatterns` **and** a clean case to
  `TestCheckIgnoresCleanCommands`. A rule without a negative test will eventually eat a false
  positive into the wild - that is how `PATH-SEPARATOR` once flagged `https://`.

Then:

```console
go generate ./... && go test ./... && make cross
```

## Changing the quoter

`internal/winquote` must keep two properties:

- **Compatibility**: for every stored argv, our rendering must round-trip back to that argv,
  which is the same guarantee CPython's `subprocess.list2cmdline` is aiming at. Golden vectors
  live in `testdata/list2cmdline.json`; refresh or verify them with
  `python3 testdata/gen_list2cmdline.py` (`--check` in CI). Tests:
  `TestGoldenAgainstCPython`, `TestExactQuoting`, `TestParseDocumentedExamples`.
- **Safety**: stricter than CPython where CPython is wrong for a shell - e.g. a newline inside
  an argument forces quoting. Any deliberate divergence needs a test and a sentence in
  `docs/SPEC.md` explaining why it is safe.

Never loosen `RoundTrip`. `TestRandomRoundTrip` runs 20 000 adversarial vectors over the
backslash/quote/metacharacter space; if you break the invariant, it will find it.

## Documentation

- `docs/SPEC.md` is normative: use MUST/SHOULD/MAY with intent, and number requirements R1–R12.
  Adding a requirement means updating the conformance checklist in the same PR.
- `docs/PITFALLS.md` entries follow `error text -> real cause -> verified fix`.
- `docs/RECIPES.md` transcripts are copied from terminal output, not typed from memory.

## Pull requests

Keep them small and single-purpose. CI must be green: `gofmt`, `go vet`, `go test ./...`,
cross builds for five platforms, and the Windows smoke job on `windows-latest`.

If you change behaviour that an adapter documents, update `adapters/README.md` and
`snippets/AGENTS.md` in the same commit.
