# Pitfalls: error text → real cause → verified fix

Ordered by how often they burn agent turns. Each entry names the message the model sees, because
that message is the reason the retry loop continues: it blames the program, not the parser.

## 1. `The token '&&' is not a valid statement separator in this version.`

* **Cause:** Windows PowerShell 5.1. Pipeline chain operators arrived in PowerShell 7.0.
* **Not the cause:** quoting. Re-escaping `&&` can never work.
* **Fix:** `pwsh` (7+), or sequence in the harness, or:
  ```powershell
  git add -A
  if ($LASTEXITCODE -ne 0) { throw "add failed" }
  git commit -m $msg
  ```

## 2. `InvalidEndOfLine` / `UnexpectedToken` / `MissingArgument`

* **Cause:** bash-shaped syntax in PowerShell: `$(cmd)` substitution in a cmd string, `\` line
  continuation, `export FOO=bar`, `cmd1 || cmd2`, or an unterminated `'`.
* **Fix:** PowerShell literals use `'…'` with `''` for an embedded quote; the continuation
  character is `` ` ``; env vars are `$env:FOO='bar'`. If the payload contains data *and* shell
  syntax, move it to a `.ps1` file (R2).

## 3. Arguments containing `"` arrive mangled or vanish

`git commit -m "fix \"x\""` → git sees `fix` `\` `x` `\` as separate arguments.

* **Cause:** `$PSNativeCommandArgumentPassing` is `Legacy` in 5.1 (and 7.x before 7.3): embedded
  double quotes are **dropped** when PowerShell builds the child's command line. Empty arguments
  are dropped too.
* **Fix (any one):**
  ```powershell
  $PSNativeCommandArgumentPassing = 'Windows'   # pwsh 7.3+, put in the -Command preamble
  git commit -m 'fix "x"'                       # single quotes: no re-parse of the payload
  ```
  or let the runner pass argv directly:
  `wexec run -- git commit -m 'fix "x"'`, which encodes with the `CommandLineToArgvW` rules and
  verifies the round-trip.

## 4. `node` / `npm` / `yarn` / `tsc`: `'npm' is not recognized` — or — *not a valid Win32 application*

* **Cause A:** npm-family commands are `.cmd` shims. `CreateProcess` cannot start a `.cmd`
  without `cmd.exe`, so harnesses "fix" it with `shell:true` — and re-enter the quoting problem.
* **Cause B:** the real `node.exe` is not on PATH (nvm-windows keeps it under
  `%APPDATA%\nvm\v<ver>`; a new shell may not have it).
* **Fix:** resolve `PATHEXT` in the runner (`wexec run` does), or call `npm.cmd` explicitly.
  Never solve a `.cmd` shim by adding a shell layer.

## 5. `python` exits `9009` instantly, or opens the Microsoft Store

* **Cause:** `%LOCALAPPDATA%\Microsoft\WindowsApps\python.exe` is an *app execution alias stub*.
  Non-interactively it does not run your script; it exits 9009 (or 9009-equivalent) — which looks
  like "command not found" caused by bad syntax.
* **Fix:** `py -3 script.py` (the launcher), or an absolute venv path
  (`.\.venv\Scripts\python.exe`). Probe with `where.exe python` and reject `WindowsApps` hits.
  `wexec doctor` reports this as a host risk.

## 6. `curl: (3) URL rejected` / `Invoke-WebRequest : Cannot bind parameter 'Uri'`

* **Cause:** in `powershell.exe`, `curl` and `wget` are **aliases for `Invoke-WebRequest`**, so
  `-sSL` is parsed as PowerShell parameters (`-s` is ambiguous) and `https://…` lands in `-Uri`
  wrongly. The failure reads like a network problem.
* **Fix:** always write `curl.exe` (present on Windows 10 1803+), or use
  `Invoke-WebRequest -Uri $u -OutFile $f -UseBasicParsing`.

## 7. `grep` / `sed` / `awk` / `cat` / `head` / `which` / `sudo` / `chmod` are not recognized

* **Cause:** absent from a clean Windows install (they ship only inside Git Bash/WSL).
* **Fix:** `Select-String`, `-replace`/`switch`, `Get-Content -TotalCount/-Tail`, `Get-Command`,
  elevation is not available non-interactively (report the prerequisite instead of retrying).
  If the project genuinely needs a POSIX toolchain, choose Git Bash or WSL *explicitly* and state
  it — do not emit bash and hope.

## 8. `wmic` is not recognized (works on some machines only)

* **Cause:** deprecated, removed in Windows 11 24H2+. Also `Get-WmiObject` is gone in PowerShell 7.
* **Fix:** `Get-CimInstance Win32_Process -Filter "name='node.exe'" | Select-Object ProcessId`.

## 9. Out-of-process work never stops: port stays bound after "killing" the server

* **Cause:** `TerminateProcess` / `Stop-Process` / `taskkill /IM` kill the parent only. Node,
  Java, `dotnet watch` and webpack leave children holding the port; the next attempt fails with
  `EADDRINUSE`, and the model concludes its *command* was wrong.
* **Fix:** `taskkill /PID <pid> /T /F`, or a job object. A harness must do this on timeout
  (`wexec run` does, and reports `timedOut` separately from failure).

## 10. `robocopy` "fails" with exit code 1 and the agent copies the tree again

* **Cause:** robocopy exit codes 0–7 are success (1 = files copied, 2 = extras detected,
  3 = both, 7 = failures *and* copies). Same class: `findstr` 1 = no match, `fc` 1 = files differ,
  `git grep` 1 = no hit.
* **Fix:** a non-zero-is-not-failure allowlist:
  ```powershell
  robocopy $src $dst /MIR
  if ($LASTEXITCODE -gt 7) { throw "robocopy failed: $LASTEXITCODE" }
  ```

## 11. `if ($?)` reports failure although the program exited 0

* **Cause:** `$?` is a Boolean about the last *cmdlet*, and in 5.1 a native program writing to
  stderr sets it `$false` — which `git`, `pip`, `npm`, and most compilers do on success.
* **Fix:** read `$LASTEXITCODE`. Keep `$ErrorActionPreference='Stop'` for cmdlets. Do not merge
  stderr into the error stream with `2>&1` when the program logs to stderr; use `*>` to a file,
  or capture the two streams separately in the harness.

## 12. Chinese/Japanese output becomes `???` or `ä¸­æ–‡`

* **Cause:** the console uses the OEM codepage (cp936 on zh-CN, cp437/cp1252 on en-US) while the
  harness decodes UTF-8. `chcp 65001` changes it for cmd but breaks some legacy tools, and it does
  not affect the *pipe* encoding PowerShell uses for child output.
* **Fix:** set the child's environment, not just the console:
  ```powershell
  [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
  $OutputEncoding = [Console]::OutputEncoding
  ```
  plus `PYTHONUTF8=1`, `PYTHONIOENCODING=utf-8` for Python. Write files as UTF-8 **without BOM**.

## 13. Redirected files are unreadable / `git diff` shows every line changed

* **Cause:** 5.1 `Out-File` / `>` writes **UTF-16LE with BOM**; PowerShell here-strings emit
  CRLF; `core.autocrlf=true` rewrites on checkout.
* **Fix:** `Set-Content -Encoding utf8NoBOM` (7) / `[IO.File]::WriteAllText` with
  `UTF8Encoding($false)`; ship `.gitattributes` with `* text=auto eol=lf` for scripts and
  `*.ps1 text eol=crlf` if you must.
* **Same symptom, second owner (the false-green variant):** Python, not PowerShell. `Path.write_text()`
  and `open(p, "w")` translate `\n` to `os.linesep` on every write, so editing one line of an
  LF-tracked file rewrites all of it to CRLF - measured on a 845-line README: `crlf=0` before,
  `crlf=845` after, +819 bytes from a 26-character edit. `git diff` still reports *one* changed line
  because autocrlf normalizes at check-in, so nothing on the git side warns you, while a packer that
  zips the **working tree** ships bytes that differ from `HEAD`.
* **Fix for that one:** `open(p, "w", newline="")` / `Path.write_bytes()` wherever the file's bytes are
  the artifact, and count CRLFs in the archive you ship rather than in the tree you edited.

## 14. `'C:\Program' is not recognized`

* **Cause:** an unquoted path with spaces, or the *opposite*: `cmd /c "C:\Program Files\x.exe" /c "a b"`
  where cmd's outer-quote stripping rule (four conditions) decides whether the quotes survive.
* **Fix:** never hand a spaced path to a shell unquoted; better, launch argv so no shell sees it.
  If you must use `cmd /c`, keep exactly one command per call.

## 15. `The system cannot find the path specified` for a path that clearly exists

* **Cause A:** >260 chars (`MAX_PATH`) — typical in `node_modules`, deep test fixtures, or a long
  temp dir. Error text looks like a syntax failure.
* **Cause B:** a trailing `\` before a closing quote ate the quote (§16).
* **Fix:** enable `LongPathsEnabled`, use `\\?\`-prefixed absolute paths, shorten the root
  (`subst X: C:\very\long`), or move the build dir (`spt` / shorter `TMP`).

## 16. The next argument got swallowed / became part of the previous one

```console
$ wexec parse -- 'prog "C:\Program Files\x\" next arg'
argc = 2
  argv[0] = "prog"
  argv[1] = "C:\\Program Files\\x\" next arg"
```

* **Cause:** `2n+1` backslashes before `"` produce a *literal* quote and do **not** end the quoted
  region. A trailing `\"` therefore continues the argument.
* **Fix:** drop the trailing separator, or double it (`\\` before the closing quote). Do this in
  code (`winquote.Quote`), never by hand — that is R10.

## 17. Command hangs until the harness timeout

* **Cause:** the program prompts (git credentials, `npm init`, `docker login`, `pip` confirmations,
  pagers like `less`/`more`) and there is no TTY.
* **Fix:** non-interactive flags always: `-y/--yes`, `--quiet`, `CI=true`,
  `GIT_TERMINAL_PROMPT=0`, `GIT_PAGER=cat`, `PAGER=cat`, `DEBIAN_FRONTEND=noninteractive`
  equivalents; feed stdin from `NUL`/`$null`. Treat a prompt as a policy failure, not a retry.

## 18. `/dev/null` creates files, or `Out-File : Could not find a part of the path '\dev\null'`

* **Fix:** PowerShell `> $null` or `| Out-Null`; cmd `>nul`; `/dev/null` only inside Git Bash/WSL.

## 19. `~` and `$HOME` appear as literal text inside a file name

* **Cause:** cmd has no tilde expansion; PowerShell resolves `~` only in provider paths, so
  `git show HEAD:~/x` or `cat ~/cfg.json` passes the literal `~/…` to the child.
* **Fix:** let the harness expand before exec, or `$env:USERPROFILE`; use absolute paths in
  anything a native tool reads.

## 20. `taskkill /IM node.exe` and friends: path conversion inside Git Bash

* **Cause:** MSYS rewrites arguments that start with `/` into Windows paths — `/IM` becomes
  `C:\Program Files\Git\IM`.
* **Fix:** `MSYS_NO_PATHCONV=1` and `MSYS2_ARG_CONV_EXCL='*'`, or double the slash (`//IM`), or
  run Windows tools outside Git Bash.
* **The dangerous direction is silence, not an error:** `schtasks /query /fo CSV | grep comfy`
  returned *empty output, exit 0* on a host with four matching tasks (2026-12-27, verified: the
  same command with `MSYS2_ARG_CONV_EXCL='*'` in it returned 627 lines and 4 hits). A query that
  comes back empty is what an agent reads as "this thing does not exist", so the wrong conclusion
  is reached without any failure to investigate. Before concluding absence from an empty result,
  run one positive control with the filter removed and check you get rows at all.

## 21. The command worked when run by hand and failed from the agent

* **Causes to check, in order:** different PATH (service account, no user profile), 32/64-bit
  redirection (`C:\Windows\SysWOW64` vs `System32`), elevation (UAC virtualization writes to
  `VirtualStore`), an execution-policy block (`powershell.exe` script won't run), antivirus or
  Mark-of-the-Web on a downloaded exe (`Unblock-File`), a mapped drive absent in the service
  session, and a working directory that is `C:\Windows\System32`.
* **Fix:** the harness must report shell, cwd, and the resolved executable path (`wexec run`
  returns `resolvedPath`), so "works manually" becomes a diffable comparison.

## 22. `for /f` / `%i` works in a prompt but not in a `.bat`

* **Cause:** in batch files, loop variables and sometimes `%` need doubling (`%%i`), and delayed
  expansion (`!VAR!`) must be enabled for values written inside a block.
* **Fix:** prefer PowerShell scripts over `.bat` for anything with logic; if a `.bat` is required,
  `setlocal EnableDelayedExpansion`.

## 23. `mkdir` output text or `cd` did not persist

* **Cause:** `cd` / `Set-Location` affects only that process — every tool call is a new process.
* **Fix:** pass an explicit working directory per call (`wexec run --dir`, `git -C <path>`), never
  rely on session state. Same for `set X=1`.

## 24. Git says `dubious ownership` (or silently refuses)

* **Cause:** the repo is owned by another account (common after a VM/WSL or admin-clone switch).
* **Fix:** `git config --global --add safe.directory <path>`; do not "fix" it by re-quoting the
  git command.

## 25. Symlinks, junctions and permissions

* **Cause:** `New-Item -ItemType SymbolicLink` needs Developer Mode or elevation; a checkout with
  symlinks under `core.symlinks=false` yields text files containing the target path.
* **Fix:** `git config core.symlinks true` + enable Developer Mode, or use junctions
  (`New-Item -ItemType Junction`) which do not require elevation on the same volume.

## 26. `UnicodeEncodeError: 'charmap' codec can't encode characters in position 0-1: character maps to <undefined>`

* **Cause:** the script ran under `python -I`, and `-I` implies `-E`, which discards every `PYTHON*`
  environment variable — including the `PYTHONIOENCODING=utf-8` / `PYTHONUTF8=1` that were set to
  fix exactly this. stdout then falls back to the host ANSI codepage (cp1252 on en-US, cp936 on
  zh-CN) and the first non-ASCII print kills the run. The message looks like bad bytes in the input
  data, so agents go looking for a corrupt file; it is the flag.
* **Fix:** wrap the stream inside the script, since isolated mode is the correct way to run code
  against an untrusted tree:
  ```python
  import io, sys
  sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding="utf-8")
  ```
  Verified 2026-12-27 on a cp1252 host, `PYTHONIOENCODING=utf-8` exported for all three runs:
  `python -I -c "print('中文')"` → UnicodeEncodeError, exit 1 · `python -c "print('中文')"` → `中文`,
  exit 0 · `python -I` with the wrapper above → `中文 ok`, exit 0. `python -I -c` printing
  `sys.stdout.encoding` reports `cp1252`, which is the proof that the variable never arrived.
  Dropping `-I` also "works" and is the wrong fix.
* **The mirror-image trap (this one hides the bug instead of showing it):** a session habit of running
  tests as `python -X utf8 -m unittest …` makes an entire suite green on a cp1252 host while the same
  commit goes red on a Windows CI runner, because `-X utf8` forces UTF-8 on std streams and removes the
  fallback path the tool crashes on. Measured 2026-12-28: same 358 tests, `OK` with `-X utf8`,
  `UnicodeEncodeError` on the one Chinese `print` without it; the CI legs that failed were both
  `windows-latest`, both ubuntu legs green. Related asymmetry, measured on the same host just now:
  `sys.stdout` is `cp1252/surrogateescape` and still raises on CJK (surrogateescape only covers lone
  surrogates), while `sys.stderr` is `cp1252/backslashreplace` and never does - `python -c
  "raise SystemExit('中文 测试')"` printed `\u4e2d\u6587 \u6d4b\u8bd5` and exited 1 cleanly. So a Chinese
  *error message* is safe and a Chinese *report line* is not, which is why tools die while printing
  findings and never while explaining the crash.
* **Fix:** run encoding-adjacent checks **once without** `-X utf8` / `PYTHONUTF8`, and wrap the printer
  rather than the interpreter flag: `try: print(t) except UnicodeEncodeError: sys.stdout.buffer.write(...)`
  - plus two assertions in opposite directions (Chinese line survives a cp1252 stream, ASCII line still
  leaves the console encoding untouched), remembering that `TextIOWrapper` buffers so you must `flush()`
  before reading the captured bytes or the green is vacuous.
* **Third owner of the same flag, on the write side:** `open(p, "w")` and `Path.write_text()` encode
  with the *locale* codepage too, so a script that writes Chinese into a file dies with
  `UnicodeEncodeError: 'charmap' codec can't encode characters in position 9-12` raised from
  `...\Lib\encodings\cp1252.py` - measured 2026-12-28, `python -I` against a UTF-8 source string. The
  traceback quotes literal CJK from your own code, so it reads as corrupt input data; the real cause is
  the omitted `encoding="utf-8"` (`-I` discarded `PYTHONUTF8`, as above).
* **Fix for that one:** pass `encoding="utf-8"` *and* `newline=""` on every text write whose bytes matter.
  Both traps live on the same call: `-I` decides the codepage, the default `newline` decides CRLF (§13).

## 27. The background task reported success and its output file is missing or half-written

* **Cause:** the command string ended with `&` (or was `nohup … &`) *inside* a task the harness
  already runs in the background. The wrapper waits on the shell process it started; `&` moves the
  real work into a grandchild, so the shell exits 0 immediately and the completion notice fires —
  with `cmd` still running and writing. Observed 2026-12-27: the notice said "processes appear to
  have exited" seconds into a multi-minute render, and reading the product then gave an empty file.
* **Fix:** submit the foreground form (`ffmpeg -i in.mp4 out.mp4`), raise the task's timeout, and
  start one background task per parallel job. Never treat "process exited" as "work finished":
  verify the artifact exists, its byte size is stable across two reads, and a completion marker
  line is present in its log.

## 28. A file named after a variable's own name, or an artifact silently overwritten

* **Cause:** `${p=house_vertical}` in bash is not a default value — it is *assign `house_vertical`
  to `p` if unset, then expand `p`*. Used to build an output name it writes the literal alternative
  into the filename and clobbers whatever already lives there. Real damage on 2026-12-27: one QC
  report landed as `ep04_v3_house_vertical.json` and a shared `ep04_v3.md` was overwritten, losing
  a result set. Nothing fails, so nothing is reported.
* **Fix:** `${p:-house_vertical}` is the side-effect-free default. For any command whose file name
  comes from a variable, `echo` the expanded path before the write, or enumerate the cases
  explicitly (`for prof in house platform; do …`) instead of relying on an expansion to carry the
  distinction.

## 29. `build cache is required, but could not be located: GOCACHE is not defined and %LocalAppData% is not defined`

* **Cause:** this is MSYS2/cygwin `make` (GNU Make 4.4.1, `Built for x86_64-pc-cygwin`) launching the
  recipe in a *cleaned* environment: variables exported in the calling shell do not arrive. Measured
  2026-12-27 with a probe target - `GOCACHE=SENTINEL make -f probe.mk probe` printed `[GOCACHE=[]]`
  while `[HOME=/home/love]` survived. So the Windows `go.exe` in the recipe gets no GOCACHE, no
  usable `%LocalAppData%`, and an MSYS `/home/...` it cannot use - it aborts before compiling. The
  identical command run in the same shell **outside** make succeeds, which makes it look like make
  broke the toolchain.
* **Fix:** pass the variable where make will forward it - as a make argument, or export the whole
  environment with `-e`:
  ```sh
  make GOCACHE="$LOCALAPPDATA/go-build" cross     # verified: builds all five targets
  make -e fmt-check                               # verified: exits 0
  ```
  Do not "fix" this by editing the Makefile or by moving caches: the Makefile is correct on a host
  where the environment propagates (Linux CI), and this is the harness layer's problem.
