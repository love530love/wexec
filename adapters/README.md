# Harness adapters

Wire Windows execution into the agent you actually use. Each recipe installs the same three
things: the model-facing rules (`snippets/AGENTS.md`), a way to run commands through
`wexec run` (argv-first), and the pre-flight gate (`wexec lint`).

## Claude Code

Claude Code on Windows needs Git for Windows for its Bash tool; without it, shell calls fall
back to PowerShell. `wexec` gives you a deterministic path instead.

1. Print the rules and append them to the project memory file. Do not use `>` on Windows
   PowerShell 5.1 - it writes UTF-16LE and the file looks like mojibake everywhere else:
   ```powershell
   [IO.File]::AppendAllText("CLAUDE.md", (wexec snippet) -join "`n", [Text.UTF8Encoding]::new($false))
   ```
2. Add a `PreToolUse` hook so every shell command is linted before it runs. In
   `.claude/settings.json`:
   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "matcher": "Bash",
           "hooks": [
             { "type": "command", "command": "wexec lint --shell powershell" }
           ]
         }
       ]
     }
   }
   ```
   With no argv, `wexec lint` reads the command from stdin, prints the findings, and exits
   `2` on any `error` finding - the signal Claude Code uses to block the call and hand the
   reason back to the model.
3. Tell the model to run commands as argv: prefix with `wexec run --json --`.

## Codex / AGENTS.md harnesses

`AGENTS.md` is read by several CLI agents. Put the block at the repo root:

```powershell
[IO.File]::WriteAllText("AGENTS.md", (wexec snippet) -join "`n", [Text.UTF8Encoding]::new($false))
```

Because the rules live in a file the agent already loads, no adapter code is required -
the contract is the integration.

## Cursor

Cursor's project rules live in `.cursor/rules/`:

```powershell
New-Item -ItemType Directory -Force .cursor/rules | Out-Null
$rule = "---`ndescription: Windows command execution contract`nalwaysApply: true`n---`n`n" + ((wexec snippet) -join "`n")
[IO.File]::WriteAllText("$PWD\.cursor\rules\windows-execution.mdc", $rule, [Text.UTF8Encoding]::new($false))
```

`wexec snippet` prints the pasteable block, so the rules stay in one file in this repo and
each harness just ingests it.

## MCP servers

If your agent reaches the shell through an MCP tool, make the tool a thin wrapper around
`wexec run` so argument vectors never pass through a shell at all:

```js
// node
import { execFile } from "node:child_process";
server.tool("run", { argv: { type: "array", items: { type: "string" } } },
  ({ argv }) => new Promise((res) =>
    execFile("wexec", ["run", "--json", "--", ...argv],
      (e, stdout, stderr) => res(JSON.parse(stdout || "{}")))));
```

```python
# python
subprocess.run(["wexec", "run", "--json", "--", *argv], check=False)
```

The agent supplies `argv`; `wexec run` renders the single correct `CreateProcessW` string.
That removes the entire quoting failure class from the tool, which is stronger than prompting.

## CI / pre-commit

Add the drift check and the cross build to CI so the rules and docs cannot rot:

```yaml
- run: go test ./...
- run: GOOS=windows GOARCH=amd64 go build ./...
- run: gofmt -l . | tee /dev/stderr | test -z "$(cat)"
```

For the full GitHub Actions setup, see [`.github/workflows/ci.yml`](../.github/workflows/ci.yml).

## Anything else (custom agent loops)

1. Load `rules/antipatterns.json` (data, no binary needed).
2. Before executing, match each rule's `pattern` (RE2 regex) against the command string for the target shell; on `error`, refuse and return `why` + `fix`.
3. Execute as an argv vector (`execve`/`subprocess.run(list)`/`execFile`), never through `cmd /c` or a shell string.
4. Set the environment explicitly: UTF-8 code page and `PYTHONUTF8=1`.
5. Treat the exit code as the only success signal; kill whole process trees on timeout.

That subset is the whole contract in five lines; the rest of this repo is the reasoning and
the verified counter-examples.
