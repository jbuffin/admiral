# Installs Admiral from a release zip. Needs no administrator rights and writes only
# under PREFIX and, to add its bin folder, to your own PATH. When your Admiral service
# runs from that folder, it restarts it.
#
#   irm https://raw.githubusercontent.com/jbuffin/admiral/main/packaging/install.ps1 | iex
#
# $env:PREFIX           where bin\admiral.exe and bin\admiralw.exe go (default %LOCALAPPDATA%\Programs\Admiral)
# $env:ADMIRAL_VERSION  the release to download (default: the newest that carries a
#                       zip for this machine)
# $env:ADMIRAL_ZIP      a local zip to install instead; its checksum is the file
#                       next to it with ".sha256" appended
# $env:ADMIRAL_RELEASES_URL  test seam: where to read the release list
#
# Windows PowerShell 5.1 and PowerShell 7 run this: keep it ASCII, and use nothing newer than 5.1.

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

# Test-Core says this is PowerShell 7, on modern .NET rather than .NET Framework.
function Test-Core { $PSVersionTable.PSEdition -eq 'Core' }

# 5.1 follows a redirect from HTTPS to HTTP, so the hops are taken here and each is checked.
function Resolve-Url($url) {
    for ($hop = 0; $hop -lt 10; $hop++) {
        if (-not $env:ADMIRAL_RELEASES_URL -and $url -notlike 'https://*') { throw "refusing to download $url" }
        # 7 refuses that redirect itself.
        if (Test-Core) { return $url }
        $request = [Net.WebRequest]::Create($url)
        $request.AllowAutoRedirect = $false
        $request.UserAgent = 'Admiral-install.ps1'
        $response = $request.GetResponse()
        $location = $response.Headers['Location']
        $response.Close()
        if (-not $location) { return $url }
        $url = (New-Object Uri([Uri]$url, $location)).AbsoluteUri
    }
    throw "too many redirects from $url"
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
    $text = (Invoke-WebRequest -Uri (Resolve-Url $list) -UseBasicParsing -UserAgent 'Admiral-install.ps1').Content
    if (Test-Core) {
        $releases = $text | ConvertFrom-Json
    } else {
        # Not ConvertFrom-Json: 5.1 stops at 2 MB.
        Add-Type -AssemblyName System.Web.Extensions
        $json = New-Object System.Web.Script.Serialization.JavaScriptSerializer
        $json.MaxJsonLength = [int]::MaxValue
        $releases = $json.DeserializeObject($text)
    }
    foreach ($release in $releases) {
        if ($release.draft -or $release.prerelease -or $release.tag_name -cnotmatch '^v[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$') { continue }
        $name = "admiral-$($release.tag_name.Substring(1))-windows-$arch.zip"
        foreach ($asset in $release.assets) {
            if ($asset.name -ceq $name) { return $asset.browser_download_url }
        }
    }
    throw "no release carries a zip for windows-$arch"
}

function Save-Url($url, $file) {
    try { Invoke-WebRequest -Uri (Resolve-Url $url) -OutFile $file -UseBasicParsing }
    catch { throw "could not download $url : $_" }
}

# Get-FileHash is a script function in 5.1, which the execution policy can block.
function Get-Sha256($file) {
    $sha = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($file)
    try { -join ($sha.ComputeHash($stream) | ForEach-Object { $_.ToString('x2') }) }
    finally { $stream.Dispose(); $sha.Dispose() }
}

# Assert-Private refuses a folder that someone else owns or can change: admiral.exe runs from it.
# It never rewrites one. SIDs, because group names are translated.
function Assert-Private($dir) {
    if (-not (Test-Path -LiteralPath $dir)) { return }
    if (Test-Core) {
        $acl = [IO.FileSystemAclExtensions]::GetAccessControl((New-Object IO.DirectoryInfo($dir)), 'Owner, Access')
    } else {
        $acl = [IO.Directory]::GetAccessControl($dir, 'Owner, Access')
    }
    $sidType = [Security.Principal.SecurityIdentifier]
    # You, SYSTEM, Administrators, TrustedInstaller.
    $trusted = @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value, 'S-1-5-18', 'S-1-5-32-544',
        'S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464')
    $open = $trusted -notcontains $acl.GetOwner($sidType).Value
    # Inherit-only entries count too: they are what new files get.
    foreach ($rule in $acl.GetAccessRules($true, $true, $sidType)) {
        # CREATOR OWNER gives only to whoever could already create the file.
        if ($rule.AccessControlType -ne 'Allow' -or $rule.IdentityReference.Value -eq 'S-1-3-0') { continue }
        # Write, append, attributes, delete, permissions, owner, generic write and generic all.
        if (([int]$rule.FileSystemRights -band 0x500D0156) -and $trusted -notcontains $rule.IdentityReference.Value) { $open = $true }
    }
    if ($open) { throw "install.ps1: other users can change $dir, so Admiral won't install there. Set `$env:PREFIX to a folder in your profile." }
}

# New-Private creates dir, and any parent it lacks, closed to other users from the start.
function New-Private($dir) {
    if (Test-Path -LiteralPath $dir) { return }
    New-Private (Split-Path -Parent $dir)
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($sid in @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value, 'S-1-5-18', 'S-1-5-32-544')) {
        $who = New-Object Security.Principal.SecurityIdentifier($sid)
        $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($who, 'FullControl', 'ContainerInherit, ObjectInherit', 'None', 'Allow')))
    }
    if (Test-Core) { [IO.FileSystemAclExtensions]::CreateDirectory($acl, $dir) | Out-Null }
    else { [IO.Directory]::CreateDirectory($dir, $acl) | Out-Null }
}

function Open-UserEnvironment {
    [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
}

# A registry write tells no one; removing a variable that isn't there tells new terminals to reread.
function Send-EnvironmentChange {
    [Environment]::SetEnvironmentVariable('ADMIRAL_PATH_CHANGED', [NullString]::Value, 'User')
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

# Install-Programs moves the unpacked programs into $bin as a pair. Windows lets a running program be renamed, not replaced.
function Install-Programs($from, $bin) {
    $programs = @(foreach ($name in @('admiral.exe', 'admiralw.exe')) {
        $new = Join-Path $from $name
        if (-not (Test-Path -LiteralPath $new)) { throw "the zip has no $name" }
        $target = Join-Path $bin $name
        New-Object psobject -Property @{ New = $new; Target = $target; Had = (Test-Path -LiteralPath $target); Aside = "$target.old-$([Guid]::NewGuid().ToString('N'))" }
    })
    New-Item -ItemType Directory -Force -Path $bin | Out-Null
    $done = $false
    # finally, not catch: Ctrl+C skips a catch.
    try {
        foreach ($program in $programs) {
            if (Test-Path -LiteralPath $program.Target) { Move-Item -LiteralPath $program.Target -Destination $program.Aside }
        }
        foreach ($program in $programs) { Move-Item -LiteralPath $program.New -Destination $program.Target }
        $done = $true
    } finally {
        if (-not $done) { foreach ($program in $programs) { Restore-Program $program } }
    }
    # This run's and an earlier one's renamed programs, and nothing else; one that is still running stays.
    Get-ChildItem -LiteralPath $bin -File | Where-Object { $_.Name -match '^admiralw?\.exe\.old-[0-9a-f]{32}$' } |
        Remove-Item -Force -ErrorAction SilentlyContinue
    foreach ($program in $programs) { Write-Host "Installed $($program.Target)" }
}

# Restore-Program undoes what Install-Programs did to one program. It never throws, so the other is restored too.
function Restore-Program($program) {
    try {
        # A move to another drive can copy and leave its source, so a missing source is not the only sign the target is new.
        $replaced = -not $program.Had -or (Test-Path -LiteralPath $program.Aside) -or -not (Test-Path -LiteralPath $program.New)
        # The new program may be running, so it is renamed, not deleted.
        if ($replaced -and (Test-Path -LiteralPath $program.Target)) {
            $rejected = "$($program.Target).old-$([Guid]::NewGuid().ToString('N'))"
            Move-Item -LiteralPath $program.Target -Destination $rejected
            Remove-Item -LiteralPath $rejected -Force -ErrorAction SilentlyContinue
        }
        if (Test-Path -LiteralPath $program.Aside) { Move-Item -LiteralPath $program.Aside -Destination $program.Target }
    } catch {
        Write-Host "warning: could not put $($program.Target) back: $_"
        if (Test-Path -LiteralPath $program.Aside) { Write-Host "The old one is $($program.Aside)" }
    }
}

# The Task Scheduler, which this script only reads.
function Connect-Scheduler {
    $scheduler = New-Object -ComObject Schedule.Service
    $scheduler.Connect()
    $scheduler
}

# A missing task or folder, however deep PowerShell wrapped it.
function Test-NotFound($failure) {
    for ($e = $failure.Exception; $e; $e = $e.InnerException) {
        if ($e.HResult -eq -2147024894 -or $e.HResult -eq -2147024893) { return $true }
    }
    return $false
}

# Get-ServiceTask returns your Admiral task, or nothing when there is none. It throws when it can't tell.
function Get-ServiceTask {
    $scheduler = Connect-Scheduler
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    # The names admiral service looks for, in its order.
    foreach ($at in @(@('\Admiral', $sid), @('\', "Admiral-$sid"))) {
        try { return $scheduler.GetFolder($at[0]).GetTask($at[1]) }
        catch { if (-not (Test-NotFound $_)) { throw } }
    }
}

# Test-SameFolder asks the file system: a task holds the resolved path, and $bin may be linked or short.
function Test-SameFolder($bin, $program) {
    try {
        if ([IO.Path]::GetFileName($program) -ne 'admiralw.exe') { return $false }
        $mark = ".admiral-install-$([Guid]::NewGuid().ToString('N'))"
        $here = Join-Path $bin $mark
        [IO.File]::Create($here).Dispose()
        try { return [IO.File]::Exists([IO.Path]::Combine([IO.Path]::GetDirectoryName($program), $mark)) }
        finally { [IO.File]::Delete($here) }
    } catch { return $false }
}

# Invoke-Restart says whether the new admiral.exe restarted the service. Its own output goes to the person.
function Invoke-Restart($exe) {
    # Not Stop: 5.1 can make an error of a native command's stderr, and 7 of its exit code.
    $ErrorActionPreference = 'Continue'
    $PSNativeCommandUseErrorActionPreference = $false
    try { & $exe service restart | Out-Host }
    catch {
        Write-Host $_.ToString()
        return $false
    }
    return $LASTEXITCODE -eq 0
}

# Update-AdmiralService restarts the service when it runs from $bin, and says what is left to the person.
function Update-AdmiralService($bin) {
    $exe = Join-Path $bin 'admiral.exe'
    # Named in full: another install may come first on PATH.
    $admiral = "& '$($exe -replace "(['\u2018\u2019\u201a\u201b])", '$1$1')'"
    $byHand = 'An Admiral you started in a terminal is not the service''s: restart it yourself.'
    try {
        $task = Get-ServiceTask
        if ($task) {
            $program = [string]$task.Definition.Actions.Item(1).Path
            $running = $task.State -eq 4
        }
    } catch {
        Write-Host "warning: could not read Admiral's service, so it was not restarted: $_"
        Write-Host "If you run Admiral as a service, restart it: $admiral service restart"
        Write-Host $byHand
        return
    }
    if (-not $task) {
        Write-Host $byHand
        Write-Host 'Next, on a new install: admiral setup, then admiral service install'
    } elseif ($program -ne (Join-Path $bin 'admiralw.exe') -and -not (Test-SameFolder $bin $program)) {
        Write-Host "Admiral's service runs $program, not this install, so it was not restarted."
        Write-Host "To run this install as the service instead: $admiral service install"
        Write-Host $byHand
    } elseif (-not $running) {
        Write-Host "Admiral's service is not running, so it was left that way. Start it with: admiral service start"
        Write-Host $byHand
    } elseif (Invoke-Restart $exe) {
        Write-Host "Restarted Admiral's service. If its page doesn't load, see logs\admiral.log in Admiral's data folder."
        Write-Host $byHand
    } else {
        Write-Host $byHand
        # Write-Host: an error record wraps, which would split the command.
        Write-Host "Admiral's service did not restart. Run: $admiral service restart"
        # throw, not exit: under irm | iex, exit closes the person's shell.
        throw "install.ps1: the new version is installed. See the message above."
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
    Assert-Private $prefix
    Assert-Private $bin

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

        # Checked again once made: creating a folder that someone else just made succeeds.
        New-Private $prefix
        Assert-Private $prefix
        Assert-Private $bin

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

    # A locked-down registry must not leave the service on the old version.
    $noPath = $false
    try {
        if (Add-UserPath $bin) { Write-Host "Added $bin to your PATH. Open a new terminal to use admiral." }
    } catch {
        $noPath = $true
        Write-Host "warning: PATH was not set, so add $bin to it yourself: $_"
    }
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        # Write-Host: Write-Warning wraps, which would split the command.
        Write-Host 'warning: Git is missing, and Admiral needs it. Install it with:'
        Write-Host '    winget install Git.Git'
    }
    Update-AdmiralService $bin
    if ($noPath) { throw 'install.ps1: PATH was not set. See the warning above.' }
}

# Dot-sourcing only defines the functions. Under iex, $MyInvocation is the caller's, so both are checked.
if (-not ($MyInvocation.InvocationName -eq '.' -and $MyInvocation.MyCommand.Name -eq 'install.ps1')) {
    Install-Admiral
}
