# Installs Admiral from a release zip. Needs no administrator rights and writes only
# under PREFIX and, to add its bin folder, to your own PATH.
#
#   irm https://raw.githubusercontent.com/jbuffin/admiral/main/packaging/install.ps1 | iex
#
# $env:PREFIX           where bin\admiral.exe goes (default %LOCALAPPDATA%\Programs\Admiral)
# $env:ADMIRAL_VERSION  the release to download (default: the newest that carries a
#                       zip for this machine)
# $env:ADMIRAL_ZIP      a local zip to install instead; its checksum is the file
#                       next to it with ".sha256" appended
# $env:ADMIRAL_RELEASES_URL  test seam: where to read the release list
#
# Windows PowerShell 5.1 runs this: keep it ASCII, and use nothing newer.

function Test-Elevated {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

# The machine's own architecture: an x64 PowerShell on an arm64 PC reports AMD64 in its environment.
function Get-Architecture {
    $machine = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment').PROCESSOR_ARCHITECTURE
    switch ($machine) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "Admiral has no Windows build for $machine" }
    }
}

# Find-Zip returns the download URL of this architecture's zip. GitHub lists releases newest first.
function Find-Zip($arch) {
    if ($env:ADMIRAL_VERSION) {
        $version = $env:ADMIRAL_VERSION -replace '^v'
        return "https://github.com/jbuffin/admiral/releases/download/v$version/admiral-$version-windows-$arch.zip"
    }
    $list = $env:ADMIRAL_RELEASES_URL
    if (-not $list) { $list = 'https://api.github.com/repos/jbuffin/admiral/releases?per_page=100' }
    # Never releases/latest/download: the newest release may not carry Windows.
    $text = (Invoke-WebRequest -Uri $list -UseBasicParsing -UserAgent 'Admiral-install.ps1').Content
    # Not Invoke-RestMethod: 5.1 leaves a list over 2 MB as one unparsed string.
    Add-Type -AssemblyName System.Web.Extensions
    $json = New-Object System.Web.Script.Serialization.JavaScriptSerializer
    $json.MaxJsonLength = [int]::MaxValue
    $releases = $json.DeserializeObject($text)
    foreach ($release in $releases) {
        if ($release.draft -or $release.prerelease) { continue }
        $name = "admiral-$($release.tag_name -replace '^v')-windows-$arch.zip"
        foreach ($asset in $release.assets) {
            if ($asset.name -ceq $name) { return $asset.browser_download_url }
        }
    }
    throw "no release carries a zip for windows-$arch"
}

function Save-Url($url, $file) {
    if (-not $env:ADMIRAL_RELEASES_URL -and $url -notlike 'https://*') { throw "refusing to download $url" }
    try { Invoke-WebRequest -Uri $url -OutFile $file -UseBasicParsing }
    catch { throw "could not download $url : $_" }
}

# Get-FileHash is a script function in 5.1, which the execution policy can block.
function Get-Sha256($file) {
    $sha = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($file)
    try { -join ($sha.ComputeHash($stream) | ForEach-Object { $_.ToString('x2') }) }
    finally { $stream.Dispose(); $sha.Dispose() }
}

function Open-UserEnvironment {
    [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
}

# A registry write tells no one; removing a variable that isn't there tells new terminals to reread.
function Send-EnvironmentChange {
    [Environment]::SetEnvironmentVariable('ADMIRAL_PATH_CHANGED', $null, 'User')
}

# Add-UserPath adds dir to the user's PATH unless it is there, and says whether it did.
function Add-UserPath($dir) {
    $key = Open-UserEnvironment
    try {
        # Unexpanded, so %...% entries are written back as they were.
        $path = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        foreach ($entry in $path.Split(';')) {
            if ([Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\') -eq $dir.TrimEnd('\')) { return $false }
        }
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($key.GetValueNames() -contains 'Path') { $kind = $key.GetValueKind('Path') }
        $new = $dir
        if ($path) { $new = $path.TrimEnd(';') + ';' + $dir }
        $key.SetValue('Path', $new, $kind)
    } finally { $key.Close() }
    Send-EnvironmentChange
    return $true
}

# Install-Programs moves the unpacked programs into $bin. Windows lets a running program be renamed, not replaced.
function Install-Programs($from, $bin) {
    New-Item -ItemType Directory -Force -Path $bin | Out-Null
    # An earlier run's renamed programs; one that is still running stays.
    Get-ChildItem -LiteralPath $bin -Filter '*.old-*' | Remove-Item -Force -ErrorAction SilentlyContinue
    foreach ($name in @('admiral.exe')) {
        $new = Join-Path $from $name
        if (-not (Test-Path -LiteralPath $new)) { throw "the zip has no $name" }
        $target = Join-Path $bin $name
        $aside = $null
        if (Test-Path -LiteralPath $target) {
            $aside = "$target.old-$([Guid]::NewGuid().ToString('N'))"
            Move-Item -LiteralPath $target -Destination $aside
        }
        try { Move-Item -LiteralPath $new -Destination $target }
        catch {
            if ($aside) { Move-Item -LiteralPath $aside -Destination $target }
            throw
        }
        # A program still running can't be deleted; the next run takes it.
        if ($aside) { Remove-Item -LiteralPath $aside -Force -ErrorAction SilentlyContinue }
        Write-Host "Installed $target"
    }
}

function Install-Admiral {
    # Set here, not at the top, so irm | iex leaves the shell's own settings alone.
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    if (Test-Elevated) {
        throw 'install.ps1: run this from a PowerShell that is not elevated (not "Run as administrator"). Admiral installs for your user only.'
    }
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $prefix = $env:PREFIX
    if (-not $prefix) { $prefix = Join-Path $env:LOCALAPPDATA 'Programs\Admiral' }
    $prefix = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($prefix)
    $bin = Join-Path $prefix 'bin'

    $work = Join-Path ([IO.Path]::GetTempPath()) "admiral-install-$([Guid]::NewGuid().ToString('N'))"
    $unpacked = Join-Path $prefix ".unpack-$([Guid]::NewGuid().ToString('N'))"
    try {
        if ($env:ADMIRAL_ZIP) {
            $zip = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($env:ADMIRAL_ZIP)
            if (-not (Test-Path -LiteralPath $zip)) { throw "$zip not found" }
            if (-not (Test-Path -LiteralPath "$zip.sha256")) { throw "no checksum: $zip.sha256 not found" }
        } else {
            $url = Find-Zip (Get-Architecture)
            New-Item -ItemType Directory -Path $work | Out-Null
            $zip = Join-Path $work ($url -split '/')[-1]
            Save-Url $url $zip
            Save-Url "$url.sha256" "$zip.sha256"
        }
        $want = ([IO.File]::ReadAllText("$zip.sha256").Trim() -split '\s+')[0]
        $got = Get-Sha256 $zip
        if ($want -ne $got) { throw "checksum mismatch for ${zip}: expected '$want', got '$got'" }

        # Unpacked beside the target, so a failure leaves the installed Admiral as it was.
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        New-Item -ItemType Directory -Force -Path $unpacked | Out-Null
        [IO.Compression.ZipFile]::ExtractToDirectory($zip, $unpacked)
        $top = Get-ChildItem -LiteralPath $unpacked | Where-Object { $_.PSIsContainer } | Select-Object -First 1
        if (-not $top) { throw "$zip has no admiral folder" }
        Install-Programs $top.FullName $bin
    } finally {
        foreach ($dir in @($work, $unpacked)) {
            if (Test-Path -LiteralPath $dir) { Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue }
        }
    }

    if (Add-UserPath $bin) { Write-Host "Added $bin to your PATH. Open a new terminal to use admiral." }
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        # Write-Host: Write-Warning wraps, which would split the command.
        Write-Host 'warning: Git is missing, and Admiral needs it. Install it with:'
        Write-Host '    winget install Git.Git'
    }
    # Nothing restarts a running Admiral, so the person is told to.
    Write-Host 'If Admiral is running, restart it. Next, on a new install: admiral setup'
}

# Dot-sourcing only defines the functions. Under iex, $MyInvocation is the caller's, so both are checked.
if (-not ($MyInvocation.InvocationName -eq '.' -and $MyInvocation.MyCommand.Name -eq 'install.ps1')) {
    Install-Admiral
}
