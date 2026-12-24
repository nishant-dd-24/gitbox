# Gitbox installer for Windows 11 (D-051, D-086 v).
#
# Read this script before you run it. Take it from a release, not from the
# default branch. In a Windows PowerShell that was opened with "Run as
# administrator":
#
#   $v = 'vX.Y.Z'
#   Invoke-WebRequest "https://github.com/nishant-dd-24/gitbox/releases/download/$v/install.ps1" -OutFile install.ps1
#   notepad install.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1 -Version $v
#
# What it does, and nothing more:
#   1. downloads the release archive for Windows, SHA256SUMS and its
#      signature from the project's GitHub releases, without signing in;
#   2. checks the signature on SHA256SUMS against the release key written
#      below, then the archive's checksum against SHA256SUMS;
#   3. puts gitbox.exe and this script in C:\Program Files\Gitbox, where
#      only administrators can change them, and adds the folder to the PATH,
#      Gitbox to the Start menu, and an entry to Settings > Apps.
# It installs no service, starts nothing with Windows and runs nothing it
# downloaded except `gitbox --version` after the checks. Any check that
# fails stops it, and nothing is installed.
#
# Run it again with a newer version to update, or with -Uninstall to remove
# Gitbox. Neither touches anybody's projects.

[CmdletBinding()]
param(
    [string]$Version = '',
    [string]$ClientId = '',
    [switch]$ForMe,
    [switch]$NoSignature,
    [switch]$Uninstall,
    [switch]$Wait,
    [switch]$Help
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Set-StrictMode -Version 2.0

$Repo = 'nishant-dd-24/gitbox'
$Base = "https://github.com/$Repo/releases/download"
$Api = "https://api.github.com/repos/$Repo/releases/latest"
$Scheme = 'https'

# The release signing key (D-018, D-051), the same line as in install.sh.
# Empty until the key is published; see -NoSignature.
$Signers = ''

$Usage = @'
usage: install.ps1 [-Version vX.Y.Z] [-ClientId ID] [-ForMe] [-NoSignature]
       install.ps1 -Uninstall [-ForMe]

  -Version vX.Y.Z  the release to install (default: the latest release)
  -ClientId ID     the client ID of your GitHub App, which students sign in
                   with (docs/INSTALL.md); an update keeps the one it finds
  -ForMe           for this Windows account only, without an administrator.
                   Whoever else uses the account can then replace Gitbox, so
                   do not use it on a PC that people share
  -NoSignature     install with the checksum check only. Use it only while
                   no release key is published: the checksum comes from the
                   same place as the archive, so it catches a damaged
                   download, not a changed one
  -Uninstall       remove Gitbox, and leave everybody's projects
  -Wait            keep the window open at the end
'@

function Say([string]$text) { Write-Host "gitbox install: $text" }

# Start-Quiet runs a program and returns its exit code and what it said. It
# reads the file from, if there is one: with a pipe, Windows' ssh-keygen
# never ends when a signature is wrong, and PowerShell changes the bytes.
function Start-Quiet([string]$file, [string]$arguments, [string]$from) {
    if (-not $from) {
        $from = "$Tmp\nothing"
        [IO.File]::WriteAllText($from, '')
    }
    $p = Start-Process $file $arguments -RedirectStandardInput $from -RedirectStandardOutput "$Tmp\out" -RedirectStandardError "$Tmp\err" -NoNewWindow -PassThru -Wait
    New-Object PSObject -Property @{ Code = $p.ExitCode; Said = ([IO.File]::ReadAllText("$Tmp\out") + [IO.File]::ReadAllText("$Tmp\err")).Trim() }
}

function Get-File([string]$url, [string]$to, [string]$otherwise) {
    try {
        $r = Invoke-WebRequest -Uri $url -OutFile $to -UseBasicParsing -PassThru
    } catch {
        throw "$otherwise ($($_.Exception.Message))"
    }
    $from = if ($r.BaseResponse.PSObject.Properties['ResponseUri']) { $r.BaseResponse.ResponseUri } else { $r.BaseResponse.RequestMessage.RequestUri }
    if ($from.Scheme -ne $Scheme) { throw "$otherwise (it came from $from, not over HTTPS)" }
}

# The PATH as it is written in the registry, with its variables.
function Get-PathText { (Get-Item $PathKey).GetValue('Path', '', 'DoNotExpandEnvironmentNames') }
function Set-PathText([string]$text) {
    Set-ItemProperty $PathKey -Name Path -Value $text -Type ExpandString
    # Windows tells programs that the environment has changed when this sets
    # a variable, here one that does not exist and still does not after it.
    [Environment]::SetEnvironmentVariable('GITBOX_INSTALL', $null, 'User')
}
function Test-OnPath { @((Get-PathText) -split ';' | Where-Object { $_.TrimEnd('\') -eq $Dir }).Count -gt 0 }

function Assert-Closed {
    $open = @(Get-Process gitbox -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq "$Dir\gitbox.exe" })
    if ($open.Count -gt 0) { throw 'Gitbox is open on this PC. End it first (in its page: "End session"), and then try again' }
}

function Install-Gitbox {
    if ($Signers -eq '' -and -not $NoSignature) {
        throw ("this installer has no release key yet, so it cannot check the signature.`n" +
            "  Run it again with -NoSignature to install with the checksum check only,`n" +
            "  or check the release by hand (docs/INSTALL.md)")
    }
    if ($Signers -ne '' -and $NoSignature) {
        throw "-NoSignature is refused: this installer has a release key, and a`n  release it cannot verify is not installed"
    }
    if ($ClientId -cnotmatch '\A[A-Za-z0-9._-]{0,64}\z') { throw "not a client ID: $ClientId" }
    $keygen = @("$([Environment]::SystemDirectory)\OpenSSH\ssh-keygen.exe", "$Programs\Git\usr\bin\ssh-keygen.exe") | Where-Object { Test-Path $_ } | Select-Object -First 1
    if (-not $NoSignature -and -not $keygen) { throw 'needs ssh-keygen to check the signature: install Git for Windows, or the OpenSSH client from Settings > System > Optional features' }
    Assert-Closed

    # The settings, before anything is changed.
    $settings = New-Object PSObject
    if (Test-Path $Config) {
        try { $settings = [IO.File]::ReadAllText($Config) | ConvertFrom-Json } catch { throw "cannot read ${Config}: $($_.Exception.Message)" }
    }
    if ($ClientId) {
        if (-not $settings.PSObject.Properties['auth']) { $settings | Add-Member auth (New-Object PSObject) }
        $settings.auth | Add-Member client_id $ClientId -Force
    }
    $signIn = $settings.PSObject.Properties['auth'] -and $settings.auth.PSObject.Properties['client_id'] -and $settings.auth.client_id

    # Everything is put together where only those can change it who can
    # change Gitbox itself.
    $script:New = -not (Test-Path $Dir)
    New-Item -ItemType Directory -Force $Dir | Out-Null
    if ((Get-Item $Dir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "$Dir is a link to another place" }
    $script:Tmp = "$Dir\.install-" + [Guid]::NewGuid().ToString('N')
    New-Item -ItemType Directory $Tmp | Out-Null

    $v = $Version
    if (-not $v) {
        Get-File $Api "$Tmp\latest.json" 'cannot read the latest release from GitHub'
        $latest = [IO.File]::ReadAllText("$Tmp\latest.json") | ConvertFrom-Json
        if (-not $latest.PSObject.Properties['tag_name']) { throw "cannot find the latest release's version" }
        $v = [string]$latest.tag_name
    }
    # A version is a tag like v1.2.3 or v1.2.3-rc.1; it becomes part of URLs
    # and file names, so nothing else is accepted.
    if ($v -cnotmatch '\Av[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?\z') { throw "not a release version: $v" }

    $name = "gitbox-$v-windows-amd64.tar.gz"
    Say "downloading Gitbox $v for Windows"
    Get-File "$Base/$v/$name" "$Tmp\$name" "cannot download $name"
    Get-File "$Base/$v/SHA256SUMS" "$Tmp\SHA256SUMS" 'cannot download SHA256SUMS'

    if (-not $NoSignature) {
        Get-File "$Base/$v/SHA256SUMS.sig" "$Tmp\SHA256SUMS.sig" "release $v has no signature (SHA256SUMS.sig)"
        [IO.File]::WriteAllText("$Tmp\allowed_signers", "$Signers`n")
        $r = Start-Quiet $keygen "-Y verify -f `"$Tmp\allowed_signers`" -I gitbox-release -n gitbox-release -s `"$Tmp\SHA256SUMS.sig`"" "$Tmp\SHA256SUMS"
        if ($r.Code -ne 0) { throw 'the signature on SHA256SUMS is NOT valid for the Gitbox release key' }
        Say 'signature on SHA256SUMS: valid'
    } else {
        Say 'signature: NOT CHECKED (-NoSignature)'
    }

    # Exactly one line must name the archive, as "<64 hex>  <name>".
    $lines = @([IO.File]::ReadAllText("$Tmp\SHA256SUMS") -split "`n" | Where-Object { @($_ -split ' +', 2)[-1] -ceq $name })
    if ($lines.Count -ne 1) { throw "SHA256SUMS does not list $name exactly once" }
    $want = @($lines[0] -split ' +', 2)[0]
    if ($want -cnotmatch '\A[0-9a-f]{64}\z') { throw "SHA256SUMS has a malformed entry for $name" }
    if ((Get-FileHash "$Tmp\$name" -Algorithm SHA256).Hash -ne $want) { throw "checksum of $name does not match SHA256SUMS" }
    Say 'checksum: matches'

    # The archive holds gitbox.exe, LICENSE and README.md at its top level.
    # Only gitbox.exe is taken, and only if it is a regular file.
    New-Item -ItemType Directory "$Tmp\x" | Out-Null
    $r = Start-Quiet "$([Environment]::SystemDirectory)\tar.exe" "-xzf `"$Tmp\$name`" -C `"$Tmp\x`" gitbox.exe"
    $exe = Get-Item "$Tmp\x\gitbox.exe" -Force -ErrorAction SilentlyContinue
    if ($r.Code -ne 0 -or -not $exe) { throw 'the archive has no gitbox.exe' }
    if ($exe -isnot [IO.FileInfo] -or ($exe.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'gitbox.exe in the archive is not a regular file' }
    try { $r = Start-Quiet $exe.FullName '--version' } catch { throw "the downloaded gitbox.exe does not run here: $($_.Exception.Message)" }
    if ($r.Code -ne 0) { throw "the downloaded gitbox.exe does not run here: $($r.Said)" }
    if (-not $r.Said.StartsWith("gitbox $v ", 'Ordinal')) { throw "the downloaded gitbox.exe reports '$($r.Said)', not $v" }
    Copy-Item $PSCommandPath "$Tmp\install.ps1"

    # Another name first, and then the right one: Gitbox is never there by
    # halves. From here on there is an installed Gitbox.
    foreach ($f in 'gitbox.exe', 'install.ps1') {
        $from = if ($f -eq 'gitbox.exe') { $exe.FullName } else { "$Tmp\$f" }
        try {
            if (Test-Path "$Dir\$f") { [IO.File]::Replace($from, "$Dir\$f", [NullString]::Value) } else { [IO.File]::Move($from, "$Dir\$f") }
        } catch { throw "cannot write $Dir\${f}: $($_.Exception.GetBaseException().Message)" }
        $script:Installed = $true
    }
    if ($ClientId) {
        New-Item -ItemType Directory -Force (Split-Path $Config) | Out-Null
        [IO.File]::WriteAllText($Config, ($settings | ConvertTo-Json -Depth 20) + "`n")
    }

    $shell = New-Object -ComObject WScript.Shell
    $link = $shell.CreateShortcut($Menu)
    $link.TargetPath = "$Dir\gitbox.exe"
    $link.WorkingDirectory = '%USERPROFILE%'
    $link.WindowStyle = 7 # in the taskbar: Gitbox is on a page, and its window comes up when it has something to say
    $link.Description = 'Open a project from GitHub, and keep its work safe'
    $link.Save()

    $remove = "`"$([Environment]::SystemDirectory)\WindowsPowerShell\v1.0\powershell.exe`" -NoProfile -ExecutionPolicy Bypass -File `"$Dir\install.ps1`" -Uninstall" + $(if ($ForMe) { ' -ForMe' })
    New-Item -Force $Entry | Out-Null
    $values = @{ DisplayName = 'Gitbox'; DisplayVersion = $v.Substring(1); Publisher = 'Gitbox'; InstallLocation = $Dir; DisplayIcon = "$Dir\gitbox.exe"
        URLInfoAbout = "https://github.com/$Repo"; UninstallString = "$remove -Wait"; QuietUninstallString = $remove }
    foreach ($k in $values.Keys) { Set-ItemProperty $Entry -Name $k -Value $values[$k] }
    foreach ($k in 'NoModify', 'NoRepair') { Set-ItemProperty $Entry -Name $k -Value 1 -Type DWord }
    Set-ItemProperty $Entry -Name EstimatedSize -Value ([int]((Get-Item "$Dir\gitbox.exe").Length / 1KB)) -Type DWord

    if (-not (Test-OnPath)) {
        $path = Get-PathText
        Set-PathText $(if ($path -eq '') { $Dir } elseif ($path.EndsWith(';')) { "$path$Dir;" } else { "$path;$Dir" })
    }
    Say "installed $Dir\gitbox.exe ($($r.Said))"
    if ($ForMe) { Say 'whoever else uses this Windows account can replace it; on a PC that people share, install it as an administrator, without -ForMe' }
    if (-not $signIn) { Say "nobody can sign in to GitHub yet: run this again with -ClientId and your GitHub App's client ID" }
    $git = @('HKLM:\SOFTWARE\GitForWindows', 'HKCU:\SOFTWARE\GitForWindows') | Where-Object { Test-Path $_ }
    if (-not $git) { Say 'Gitbox needs Git for Windows, which is not on this PC: https://git-scm.com/download/win' }
    Say 'next: open Gitbox from the Start menu, or "gitbox" in a new terminal'
}

function Uninstall-Gitbox {
    if (-not (Test-Path $Entry) -and -not (Test-Path "$Dir\gitbox.exe")) { throw "Gitbox is not installed in $Dir" }
    Assert-Closed
    # Without the program the rest is of no use, so this comes first.
    if (Test-Path "$Dir\gitbox.exe") { Remove-Item "$Dir\gitbox.exe" -Force }
    $script:Installed = $true
    if (Test-OnPath) { Set-PathText (@((Get-PathText) -split ';' | Where-Object { $_.TrimEnd('\') -ne $Dir }) -join ';') }
    if (Test-Path $Menu) { Remove-Item $Menu -Force }
    if (Test-Path $Dir) {
        Get-ChildItem $Dir -Force | Where-Object { $_.Name -in 'install.ps1', 'config.json' -or $_.Name -like '.install-*' } | Remove-Item -Recurse -Force
        if (@(Get-ChildItem $Dir -Force).Count -eq 0) { Remove-Item $Dir -Force } else { Say "left other files in $Dir" }
    }
    if (Test-Path $Entry) { Remove-Item $Entry -Recurse -Force }
    Say 'Gitbox is removed. The projects are where they were, by default in source\repos of each Windows account'
    Say 'each account that used Gitbox also has copies of its work in AppData\Local\Gitbox; delete that folder once nobody needs them'
}

if ($Help) { Write-Host $Usage; exit 0 }

$code = 0
$Tmp = ''; $New = $false; $Installed = $false
$dirs = [Environment]
$Programs = $dirs::GetFolderPath('ProgramFiles')
if ($ForMe) {
    $Dir = $dirs::GetFolderPath('LocalApplicationData') + '\Programs\Gitbox'
    $Config = $dirs::GetFolderPath('ApplicationData') + '\Gitbox\config.json'
    $Menu = $dirs::GetFolderPath('Programs') + '\Gitbox.lnk'
    $Entry = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gitbox'
    $PathKey = 'HKCU:\Environment'
} else {
    $Dir = "$Programs\Gitbox"
    $Config = "$Dir\config.json"
    $Menu = $dirs::GetFolderPath('CommonPrograms') + '\Gitbox.lnk'
    $Entry = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Gitbox'
    $PathKey = 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment'
}
try {
    Set-Location $dirs::SystemDirectory
    if ($env:OS -ne 'Windows_NT') { throw 'this is the installer for Windows; on Linux use install.sh' }
    if (-not [Environment]::Is64BitProcess) { throw 'this is the 32-bit PowerShell; open "Windows PowerShell" instead of "Windows PowerShell (x86)"' }
    if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') { throw 'no Gitbox build for this processor; on Windows there is one for x64' }
    if (-not $Uninstall -and [Environment]::OSVersion.Version.Build -lt 22631) { throw 'Gitbox needs Windows 11, version 23H2 or newer' }
    $admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole('Administrators')
    if (-not $ForMe -and -not $admin) {
        if ($Uninstall -and $Wait -and $PSCommandPath -eq "$Dir\install.ps1") {
            # From Settings: Windows asks for an administrator.
            Start-Process "$($dirs::SystemDirectory)\WindowsPowerShell\v1.0\powershell.exe" -Verb RunAs -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$Dir\install.ps1`" -Uninstall -Wait"
            exit 0
        }
        throw ("this needs an administrator: right-click Windows PowerShell in the Start menu,`n" +
            "  choose `"Run as administrator`" and run it there. Without one, -ForMe is for this`n" +
            "  Windows account only (see -Help)")
    }
    if ($Uninstall) { Uninstall-Gitbox } else { Install-Gitbox }
} catch {
    $code = 1
    Say $_.Exception.Message
    if ($Installed -and $Uninstall) { Say 'not everything was removed; run it again' }
    elseif ($Installed) { Say 'Gitbox is there, but not all that belongs to it; run it again' }
    elseif ($Uninstall) { Say 'nothing was removed' }
    else { Say 'nothing was installed' }
} finally {
    if ($Tmp -and (Test-Path $Tmp)) { Remove-Item $Tmp -Recurse -Force -ErrorAction SilentlyContinue }
    if ($New -and -not $Installed -and (Test-Path $Dir) -and @(Get-ChildItem $Dir -Force).Count -eq 0) { Remove-Item $Dir -Force -ErrorAction SilentlyContinue }
}
if ($Wait) { [void](Read-Host 'Press Enter to close this window') }
exit $code
