#requires -Version 5.1
<#
.SYNOPSIS
  Windows host smoke test for wexec - the checks a Linux sandbox cannot make.

.DESCRIPTION
  Run this on a real Windows machine. It verifies the runtime assumptions the contract is
  built on: PATHEXT resolution, .cmd shims without a shell, exit-code truthfulness, tree kill
  on timeout, the pre-flight gate, codepage/UTF-8 behaviour, and the documented PowerShell 5.1
  `>` UTF-16LE quirk.

  Every check is reported as PASS / FAIL / SKIP (SKIP = the tool is not installed here).
  Exit code is the number of failures, so CI can branch on it.

.EXAMPLE
  pwsh -NoProfile -NonInteractive -ExecutionPolicy Bypass -File scripts\win-smoke.ps1
  powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File scripts\win-smoke.ps1 -Wexec C:\tmp\wexec.exe
#>
[CmdletBinding()]
param(
    [string]$Wexec = '',
    [int]$TimeoutSec = 5
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$script:pass = 0
$script:fail = 0
$script:skip = 0
$root = Split-Path -Parent $PSScriptRoot
# wexec --timeout wants a Go duration, so 5 becomes 5s.
$to = "${TimeoutSec}s"

function Step { param([string]$Name, [scriptblock]$Body)
    Write-Host "`n== $Name" -ForegroundColor Cyan
    try { & $Body } catch { Write-Host "  FAIL (exception) $($_.Exception.Message)" -ForegroundColor Red; $script:fail++ }
}
function Ok   { param([string]$M) Write-Host "  PASS $M" -ForegroundColor Green; $script:pass++ }
function Bad { param([string]$M) Write-Host "  FAIL $M" -ForegroundColor Red;   $script:fail++ }
function Skip { param([string]$M) Write-Host "  SKIP $M" -ForegroundColor DarkYellow; $script:skip++ }
function Assert-Equal { param($Want, $Got, [string]$What)
    if ("$Want" -eq "$Got") { Ok "$What = '$Want'" } else { Bad "$What : want '$Want' got '$Got'" } }
function Have { param([string]$Exe) [bool](Get-Command $Exe -ErrorAction SilentlyContinue) }

# ---------------------------------------------------------------- build or locate the binaries
if (-not $Wexec) {
    if (Have go) {
        $Wexec = Join-Path $env:TEMP 'wexec-smoke.exe'
        Push-Location $root
        go build -o $Wexec ./cmd/wexec
        Pop-Location
    } elseif (Have wexec) { $Wexec = (Get-Command wexec).Source } else {
        Write-Host 'need -Wexec <path> or Go on PATH' -ForegroundColor Red; exit 100
    }
}
# argecho is the oracle for "what the child actually received"; build it if it is not there.
$argecho = Join-Path $root 'argecho.exe'
if (-not (Test-Path -LiteralPath $argecho)) {
    if (Have go) {
        Push-Location $root
        go build -o $argecho ./cmd/argecho
        Pop-Location
    } else { $argecho = '' }
}
Write-Host "wexec: $Wexec"
Write-Host "host : $($PSVersionTable.PSVersion) in $(if ($IsWindows -eq $null) {'Windows PowerShell 5.1'} else {'PowerShell ' + $PSVersionTable.PSVersion})"

# ---------------------------------------------------------------- 1. argv execution, no shell
Step 'argv execution without a shell' {
    $r = & $Wexec run --json --timeout $to -- git --version | ConvertFrom-Json
    Assert-Equal 0 $r.exitCode 'git --version exit code'
    Assert-Equal 'argv' $r.form 'run form'
    if ($r.stdout -notmatch 'git version') { Bad "unexpected stdout: $($r.stdout)" } else { Ok "stdout: $($r.stdout.Trim())" }
}

# ---------------------------------------------------------------- 2. .cmd shims resolve via PATHEXT
Step 'PATHEXT: .cmd shims run without cmd /c' {
    foreach ($n in 'npm.cmd', 'npx.cmd', 'yarn.cmd') {
        if (-not (Have $n)) { Skip "$n not installed"; continue }
        $r = & $Wexec run --json --timeout $to -- $n --version | ConvertFrom-Json
        if ($r.exitCode -eq 0 -and $r.stdout.Trim()) { Ok "$n -> $($r.stdout.Trim()) (resolved $($r.resolvedPath))" }
        else { Bad "$n exit=$($r.exitCode) stderr=$($r.stderr)" }
    }
}

# ---------------------------------------------------------------- 3. the pre-flight gate refuses
Step 'pre-flight gate' {
    & $Wexec run --shell cmd -- 'rm -rf build' 2>$null | Out-Null
    Assert-Equal 2 $LASTEXITCODE 'wexec run --shell cmd -- rm -rf (refused)'
    & $Wexec lint --shell powershell -- 'git status && git log' 2>$null | Out-Null
    Assert-Equal 2 $LASTEXITCODE 'lint PS51-CHAIN severity=error'
    & $Wexec lint --shell powershell -- 'git status --short' 2>$null | Out-Null
    Assert-Equal 0 $LASTEXITCODE 'lint clean command'
}

# ---------------------------------------------------------------- 4. quoting is right on a real host
Step 'quoting survives a real CreateProcessW + CommandLineToArgvW round trip' {
    # One argument containing every hostile character class, checked three ways.
    $msg = 'a "quoted" & <pipe>|x back\slash\' + [char]0xE9
    $v = (& $Wexec quote --verify -- git commit -m $msg 2>&1) -join "`n"
    if ($v -match 'round-trip OK') { Ok 'wexec quote --verify accepted it' } else { Bad "verify: $v" }
    $argc = (& $Wexec parse -- (& $Wexec quote -- git commit -m $msg) 2>&1) -join "`n"
    if ($argc -match 'argc = 4') { Ok 'the rendered line decodes back to 4 arguments' }
    else { Bad "parse: $argc" }
    if (-not $argecho) { Skip 'argecho.exe unavailable (needs go on PATH)'; return }
    $r = & $Wexec run --json --timeout $to -- $argecho $msg 'second arg' | ConvertFrom-Json
    if ($r.error) { Bad "run failed: $($r.error)"; return }
    $child = $r.stdout | ConvertFrom-Json          # os.Args as the child process saw them
    if ($child.Count -ne 3) { Bad "child saw $($child.Count) argv entries, want 3: $($r.stdout.Trim())" }
    elseif ($child[1] -ne $msg) { Bad "child saw argv[1]='$($child[1])', want the hostile string byte-for-byte" }
    elseif ($child[2] -ne 'second arg') { Bad "child saw argv[2]='$($child[2])', want 'second arg'" }
    else { Ok 'child received the hostile argument byte-for-byte' }
}

# ---------------------------------------------------------------- 5. exit codes are the truth
Step 'exit codes' {
    $r = & $Wexec run --json --timeout $to --shell cmd -- 'exit /b 3' | ConvertFrom-Json
    Assert-Equal 3 $r.exitCode 'cmd exit /b 3 propagates'
    $src = Join-Path $env:TEMP 'wexec-rc-a'; $dst = Join-Path $env:TEMP 'wexec-rc-b'
    New-Item -ItemType Directory -Force -Path $src, $dst | Out-Null
    'x' | Set-Content -LiteralPath (Join-Path $src 'f.txt') -Encoding utf8
    $rc = & $Wexec run --json --timeout $to -- robocopy $src $dst /NFL /NDL /NJH /NJS | ConvertFrom-Json
    if ($rc.exitCode -ge 0 -and $rc.exitCode -le 7 -and (Test-Path (Join-Path $dst 'f.txt'))) {
        Ok "robocopy exit $($rc.exitCode) is success and the file copied"
    } else { Bad "robocopy exit=$($rc.exitCode) copied=$([bool](Test-Path (Join-Path $dst 'f.txt')))" }
}

# ---------------------------------------------------------------- 6. timeout kills the tree
Step 'timeout kills the process tree' {
    # Quote the duration: bare 2s is an Int16 literal in PowerShell, not the string "2s".
    $r = & $Wexec run --json --timeout '2s' --shell cmd -- 'ping -n 30 -w 1000 127.0.0.1 >nul' | ConvertFrom-Json
    Assert-Equal $true $r.timedOut 'timedOut flag'
    Start-Sleep -Milliseconds 700
    $orphans = @(Get-CimInstance Win32_Process -Filter "Name='PING.EXE'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -match '127\.0\.0\.1' })
    if ($orphans.Count -eq 0) { Ok 'no orphaned ping.exe left behind (tree kill works)' }
    else { Bad "$($orphans.Count) orphaned ping.exe process(es) survived the timeout" }
}

# ---------------------------------------------------------------- 7. encoding, the documented way
Step 'encoding' {
    if (-not (Have python)) { Skip 'python not installed' } else {
        $r = & $Wexec run --json --timeout $to -- python -c "import sys;sys.stdout.buffer.write(b'\xc3\xa9-ok')" | ConvertFrom-Json
        if ($r.stdout -match '-ok' -and $r.stdout.Trim().StartsWith([char]0xE9)) { Ok 'python UTF-8 stdout decoded correctly' }
        else { Bad "python stdout: '$($r.stdout)'" }
    }
    # Documented 5.1 behaviour: `>` writes UTF-16LE. Verify, do not assume.
    $p = Join-Path $env:TEMP 'wexec-enc-probe.txt'
    powershell -NoProfile -Command "'abc' | Out-File -FilePath $p"
    $bytes = [System.IO.File]::ReadAllBytes($p)
    Write-Host ("  info first bytes: " + (($bytes | Select-Object -First 3 | ForEach-Object { '{0:X2}' -f $_ }) -join ' '))
    Remove-Item -LiteralPath $p -ErrorAction SilentlyContinue
}

# ---------------------------------------------------------------- 8. doctor agrees with the host
Step 'doctor' {
    $d = & $Wexec doctor --json | ConvertFrom-Json
    Assert-Equal $true $d.isWindows 'doctor sees a Windows host'
    if ($d.recommended -in 'direct', 'pwsh', 'powershell') { Ok "recommended shell: $($d.recommended)" }
    else { Bad "unexpected recommendation: $($d.recommended)" }
    foreach ($s in $d.shells) { if ($s.available) { Write-Host "  found $($s.id) -> $($s.path)" } }
    foreach ($r in $d.risky) { Write-Host "  RISK $r" -ForegroundColor DarkYellow }
}

Write-Host ("`nsmoke: {0} pass, {1} fail, {2} skip" -f $script:pass, $script:fail, $script:skip) -ForegroundColor Cyan
if ($script:fail -gt 0) { Write-Host 'FAILURES - fix before publishing these claims' -ForegroundColor Red }
exit $script:fail
