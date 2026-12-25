# Run as the standard user by windows-tests.ps1: each test binary from its package's directory.
param([Parameter(Mandatory)][string]$Root)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
[Console]::OutputEncoding = [Text.Encoding]::UTF8

# The process inherits the admin's environment, so point it at this user's own folders.
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$env:USERPROFILE = (Get-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$sid").ProfileImagePath
$env:APPDATA = "$env:USERPROFILE\AppData\Roaming"
$env:LOCALAPPDATA = "$env:USERPROFILE\AppData\Local"
$env:HOMEDRIVE = Split-Path $env:USERPROFILE -Qualifier
$env:HOMEPATH = Split-Path $env:USERPROFILE -NoQualifier
$env:USERNAME = [Environment]::UserName
$env:TEMP = $env:TMP = "$env:LOCALAPPDATA\Temp"
New-Item -ItemType Directory -Force $env:TEMP | Out-Null
$env:GOCACHE = "$env:LOCALAPPDATA\go-build"
$env:GOPATH = "$env:USERPROFILE\go"

# This account is thrown away with the runner, so a test may change its Path.
$env:ADMIRAL_TEST_WRITES_USER_PATH = '1'
# And register a scheduled task.
$env:ADMIRAL_TEST_REGISTERS_TASK = '1'

# The checkout belongs to the admin, which git otherwise refuses.
git config --global --add safe.directory '*'
New-Item -ItemType SymbolicLink -Path "$env:TEMP\link-$PID" -Target $env:TEMP | Out-Null

foreach ($b in Get-Content "$Root\builds.json" -Raw | ConvertFrom-Json) {
    Set-Location $b.dir
    & "$Root\bin\$($b.name).test.exe" '-test.short' '-test.v' '-test.paniconexit0' '-test.timeout=3m' 2>&1 |
        ForEach-Object { "$_" } | Set-Content "$Root\out\$($b.name).log"
    Set-Content "$Root\out\$($b.name).exit" $LASTEXITCODE
    Write-Host "$($b.name): exit $LASTEXITCODE"
}
