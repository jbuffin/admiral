# The windows CI job's tests: build every package's test binary as the runner's admin, then run
# them as a new standard user, so they run as on an engineer's PC: not elevated.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

$repo = (Get-Location).Path
$root = 'C:\admiral-tests'
New-Item -ItemType Directory -Force "$root\bin", "$root\out" | Out-Null

$module = go list -m
$packages = go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}|{{.Dir}}{{end}}' ./... |
    Where-Object { $_ -and $_ -notmatch "^$module/e2e[|/]" }
if ($LASTEXITCODE -ne 0 -or -not $packages) { throw 'go list found no packages' }
$builds = foreach ($line in $packages) {
    $import, $dir = $line -split '\|'
    $name = ($import.Substring($module.Length).Trim('/') -replace '/', '.')
    if (-not $name) { $name = 'root' }
    [pscustomobject]@{ name = $name; import = $import; dir = $dir; tags = '' }
    # The e2e build has a listener of its own.
    if ($name -eq 'cmd.admiral') { [pscustomobject]@{ name = "$name.e2e"; import = $import; dir = $dir; tags = 'e2e' } }
}
foreach ($b in $builds) {
    go test -c -tags "$($b.tags)" -o "$root\bin\$($b.name).test.exe" $b.import
    if ($LASTEXITCODE -ne 0) { throw "build $($b.name) failed" }
}
$builds | ConvertTo-Json | Set-Content "$root\builds.json"

# Lets a standard user make symlinks, as the tests of symlinked files do.
reg add 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock' /v AllowDevelopmentWithoutDevLicense /t REG_DWORD /d 1 /f | Out-Null

$user = 'admtest'
$password = 'Aa1!' + [guid]::NewGuid().ToString('N')
Write-Host "::add-mask::$password"
$secure = ConvertTo-SecureString $password -AsPlainText -Force
New-LocalUser -Name $user -Password $secure | Out-Null
Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $user

icacls $repo /grant "${user}:(OI)(CI)RX" /T /Q | Out-Null
icacls (go env GOMODCACHE) /grant "${user}:(OI)(CI)RX" /T /Q | Out-Null
icacls $root /grant "${user}:(OI)(CI)M" /T /Q | Out-Null

$credential = [pscredential]::new(".\$user", $secure)
$process = Start-Process (Get-Process -Id $PID).Path -Credential $credential -LoadUserProfile -Wait -PassThru `
    -WorkingDirectory $root -ArgumentList '-NoProfile', '-NonInteractive', '-File', "$repo\scripts\windows-tests-as-user.ps1", $root `
    -RedirectStandardOutput "$root\user.out" -RedirectStandardError "$root\user.err"
Get-Content "$root\user.out", "$root\user.err"

$failed = @()
$counts = @{ PASS = 0; FAIL = 0; SKIP = 0 }
$skips = @{}
foreach ($b in $builds) {
    $log = "$root\out\$($b.name).log"
    $exit = "$root\out\$($b.name).exit"
    $code = if (Test-Path $exit) { (Get-Content $exit -Raw).Trim() } else { 'none' }
    $last = @{}
    $current = ''
    foreach ($line in (Get-Content $log -ErrorAction SilentlyContinue)) {
        if ($line -match '^=== (RUN|CONT|NAME)\s+(\S+)') { $current = $Matches[2] }
        elseif ($line -match '^\s*--- (PASS|FAIL|SKIP): (\S+)') {
            $counts[$Matches[1]]++
            if ($Matches[1] -eq 'SKIP') {
                $reason = if ($last[$Matches[2]]) { $last[$Matches[2]] } else { '(no reason)' }
                $skips[$reason] += @("$($b.name) $($Matches[2])")
            }
        }
        elseif ($line -match '^\s+\S+\.go:\d+: (.*)$') { $last[$current] = $Matches[1] }
    }
    if ($code -ne '0') {
        $failed += "$($b.name) (exit $code)"
        Write-Host "::group::$($b.name): exit $code"
        Get-Content $log -ErrorAction SilentlyContinue
        Write-Host '::endgroup::'
    }
}

Write-Host "`nTests and subtests: $($counts.PASS) passed, $($counts.FAIL) failed, $($counts.SKIP) skipped, in $($builds.Count) test binaries."
foreach ($s in $skips.GetEnumerator() | Sort-Object { -$_.Value.Count }) { Write-Host "  $($s.Value.Count) skipped: $($s.Key)" }

if ($process.ExitCode -ne 0) { throw "the test user's script exited $($process.ExitCode)" }
if ($failed) { throw "failed: $($failed -join ', ')" }
