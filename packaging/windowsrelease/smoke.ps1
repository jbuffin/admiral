# Smoke-checks what `make release GOOS=windows` built: the checksums, the amd64
# program's version, both zips' machine types and install.ps1 on the amd64 zip.
#
#   pwsh -File smoke.ps1 -Dist <folder> -Version <x.y.z> -Commit <short commit>
#
# install.ps1 runs with three functions replaced, so it needs no unelevated shell and
# touches no PATH, registry or Task Scheduler: Test-Elevated, Add-UserPath and
# Get-ServiceTask. It writes only under a temporary folder. The arm64 program is not run.
param(
    [Parameter(Mandatory)] [string] $Dist,
    [Parameter(Mandatory)] [string] $Version,
    [Parameter(Mandatory)] [string] $Commit
)
$ErrorActionPreference = 'Stop'
$dist = (Resolve-Path -LiteralPath $Dist).Path
$work = Join-Path ([IO.Path]::GetTempPath()) "admiral-smoke-$([Guid]::NewGuid().ToString('N'))"

# The PE header: its offset is at 0x3C, and the machine follows its 4-byte signature.
function Get-Machine($exe) {
    $bytes = [IO.File]::ReadAllBytes($exe)
    [BitConverter]::ToUInt16($bytes, [BitConverter]::ToInt32($bytes, 0x3C) + 4)
}

try {
    $machines = @{ amd64 = 0x8664; arm64 = 0xAA64 }
    foreach ($arch in 'amd64', 'arm64') {
        $zip = Join-Path $dist "admiral-$Version-windows-$arch.zip"
        $want = ((Get-Content -Raw -LiteralPath "$zip.sha256").Trim() -split '\s+')[0]
        $got = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
        if ($got -ne $want) { throw "$zip does not match its checksum" }
        $unpacked = Join-Path $work $arch
        Expand-Archive -LiteralPath $zip -DestinationPath $unpacked
        foreach ($name in 'admiral.exe', 'admiralw.exe') {
            $machine = Get-Machine (Join-Path $unpacked "admiral\$name")
            if ($machine -ne $machines[$arch]) { throw "$arch $name is built for machine $('0x{0:X4}' -f $machine)" }
        }
        Write-Host "ok: $arch checksum and machine type"
    }

    $says = & (Join-Path $work 'amd64\admiral\admiral.exe') --version
    if ($LASTEXITCODE -ne 0 -or $says -ne "admiral $Version ($Commit)") {
        throw "admiral --version said '$says' (exit $LASTEXITCODE), want 'admiral $Version ($Commit)'"
    }
    Write-Host "ok: $says"

    . (Join-Path $dist 'install.ps1')
    function Test-Elevated { $false }
    function Add-UserPath($dir) { $false }
    function Get-ServiceTask {}
    $env:PREFIX = Join-Path $work 'installed'
    $env:ADMIRAL_ZIP = Join-Path $dist "admiral-$Version-windows-amd64.zip"
    Install-Admiral
    foreach ($name in 'admiral.exe', 'admiralw.exe') {
        $installed = (Get-FileHash -LiteralPath (Join-Path $env:PREFIX "bin\$name")).Hash
        if ($installed -ne (Get-FileHash -LiteralPath (Join-Path $work "amd64\admiral\$name")).Hash) {
            throw "install.ps1 did not install the zip's $name"
        }
    }
    Write-Host 'ok: install.ps1 installed the amd64 zip'
    Write-Host 'The arm64 program was built and its machine type read, but not run: this machine cannot run it.'
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
