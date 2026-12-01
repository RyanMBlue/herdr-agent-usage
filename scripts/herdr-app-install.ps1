<#
.SYNOPSIS
Installs the herdr-app flavour of Agent Usage (app/ in this repo) into a
herdr-app home on Windows, or removes what it installed.

.DESCRIPTION
usagebar has no Windows build, and it reads the files the agents keep on the
machine they run on. So on Windows the panel shows a herdr machine's usage:
this script copies the two mods and the layout, and writes a local.json that
names that machine. The mods then run the machine's usagebar through
herdr-core. Nothing is built and no program is installed on this computer.

On the machine itself (macOS or Linux), from a clone of this repository:

    scripts/herdr-app-install.sh install-host

Then here:

    scripts\herdr-app-install.ps1 install -Machine <name>
    scripts\herdr-app-install.ps1 uninstall
    scripts\herdr-app-install.ps1 status

<name> is the machine's name in herdr-app (Settings, Machines; `hc machine ls`).

Like the bash installer, it only writes agent-usage* names under the herdr-app
home, refuses to install over anything it did not install itself, runs
`herdr-app check` on every mod it copies when herdr-app is on PATH, and rolls
back if a step fails.

.PARAMETER Machine
The herdr machine whose usagebar the panel runs. Required for install.

.PARAMETER RemoteBinary
usagebar on that machine. Default ~/.local/bin/usagebar ("~/" is that machine's home).

.PARAMETER RemoteConfigDir
usagebar's config dir on that machine. Default ~/.config/agent-usage.

.PARAMETER OpenCommand
The command a toast runs to open the panel, only for a layout whose tab bar is
not agent-usage-tabs. Default: $env:AGENT_USAGE_OPEN_COMMAND, else the mod's own.

.PARAMETER AppHome
The herdr-app home. Default: $env:HERDR_APP_HOME, else ~\.config\herdr-app.

.PARAMETER StateDir
Where the list of installed files is kept. Default: %LOCALAPPDATA%\agent-usage.
#>
[CmdletBinding()]
param(
  [Parameter(Position = 0)]
  [string]$Command = '',
  [string]$Machine = '',
  [string]$RemoteBinary = '',
  [string]$RemoteConfigDir = '',
  [string]$OpenCommand = $env:AGENT_USAGE_OPEN_COMMAND,
  [string]$AppHome = $env:HERDR_APP_HOME,
  [string]$StateDir = ''
)

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$repo = Split-Path -Parent $PSScriptRoot
if (-not $AppHome) { $AppHome = Join-Path (Join-Path $HOME '.config') 'herdr-app' }
if (-not $StateDir) {
  if ($env:LOCALAPPDATA) { $StateDir = Join-Path $env:LOCALAPPDATA 'agent-usage' }
  else { $StateDir = Join-Path (Join-Path $HOME '.config') 'agent-usage' }
}
$manifest = Join-Path $StateDir 'herdr-app-install.manifest'
$utf8 = New-Object System.Text.UTF8Encoding $false

function Say([string]$Message) { Write-Host "herdr-app-install: $Message" }
function Die([string]$Message) { throw "herdr-app-install: $Message" }

function Get-Recorded {
  if (Test-Path -LiteralPath $manifest) {
    return @(Get-Content -LiteralPath $manifest | Where-Object { $_ })
  }
  return @()
}

# The app's files: every mod folder and layout under app/, all agent-usage*.
# Each is a path relative to app/ and to the herdr-app home.
function Get-Sources {
  $out = @()
  foreach ($d in @(Get-ChildItem -LiteralPath (Join-Path (Join-Path $repo 'app') 'mods') -Directory | Sort-Object Name)) {
    $out += (Join-Path 'mods' $d.Name)
  }
  foreach ($f in @(Get-ChildItem -LiteralPath (Join-Path (Join-Path $repo 'app') 'layouts') -Filter '*.json' -File | Sort-Object Name)) {
    $out += (Join-Path 'layouts' $f.Name)
  }
  return $out
}

function Get-SourceName([string]$Rel) {
  return [System.IO.Path]::GetFileNameWithoutExtension((Split-Path -Leaf $Rel))
}

# installed.json is herdr-app's own list of what it ships.
function Test-Shipped([string]$Name) {
  $path = Join-Path $AppHome 'installed.json'
  if (-not (Test-Path -LiteralPath $path)) { return $false }
  $text = [System.IO.File]::ReadAllText($path)
  return $text.Contains('"' + $Name + '"') -or $text.Contains('"layout:' + $Name + '"')
}

function Test-HerdrApp { return [bool](Get-Command herdr-app -ErrorAction SilentlyContinue) }

function Invoke-Preflight {
  if (-not (Test-Path -LiteralPath $AppHome -PathType Container)) {
    Die "no herdr-app home at $AppHome (start herdr-app once, or pass -AppHome)"
  }
  $recorded = @(Get-Recorded)
  $clashes = @()
  foreach ($rel in @(Get-Sources)) {
    $name = Get-SourceName $rel
    if (-not $name.StartsWith('agent-usage')) { Die "refusing to install ${rel}: only agent-usage* names are allowed" }
    $dst = Join-Path $AppHome $rel
    if (Test-Shipped $name) { $clashes += "${rel}: herdr-app ships this name" }
    elseif ((Test-Path -LiteralPath $dst) -and ($recorded -notcontains $dst)) {
      $clashes += "$dst exists and was not installed by this script"
    }
  }
  if ($clashes.Count -gt 0) {
    foreach ($c in $clashes) { Write-Host "  $c" }
    Die 'name clash, nothing was changed'
  }
}

# A mod shares another mod's module through a symbolic link
# (agent-usage-tabs/model.js). herdr-app loads modules only from the mod's own
# folder, so the installed copy must be the real file. Without symlink support
# Git for Windows checks the link out as a small text file holding the target
# path; both forms are replaced by the target's content.
function Resolve-LinkedFiles([string]$SourceDir, [string]$StagedDir) {
  foreach ($file in @(Get-ChildItem -LiteralPath $SourceDir -File -Force)) {
    $target = $null
    if ($file.Attributes -band [System.IO.FileAttributes]::ReparsePoint) {
      $link = @($file.Target)[0]
      if ($link) {
        if (-not [System.IO.Path]::IsPathRooted($link)) { $link = Join-Path $SourceDir $link }
        $target = $link
      }
    }
    elseif ($file.Length -lt 260) {
      $text = [System.IO.File]::ReadAllText($file.FullName).Trim()
      if ($text -match '^\.\.?/[^\r\n]+$') {
        $candidate = Join-Path $SourceDir $text
        if (Test-Path -LiteralPath $candidate -PathType Leaf) { $target = $candidate }
      }
    }
    if (-not $target) { continue }
    if (-not (Test-Path -LiteralPath $target -PathType Leaf)) { Die "$($file.FullName) links to a missing file" }
    $staged = Join-Path $StagedDir $file.Name
    if (Test-Path -LiteralPath $staged) { Remove-Item -LiteralPath $staged -Force }
    [System.IO.File]::WriteAllBytes($staged, [System.IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $target).ProviderPath))
  }
}

# local.json tells both mods where usagebar runs. openCommand is written only
# when asked for; otherwise the mod's own default applies.
function Write-LocalJson([string]$Dir) {
  $local = [ordered]@{ machine = $Machine }
  if ($RemoteBinary) { $local.binary = $RemoteBinary }
  if ($RemoteConfigDir) { $local.configDir = $RemoteConfigDir }
  if ($OpenCommand) { $local.openCommand = $OpenCommand }
  [System.IO.File]::WriteAllText((Join-Path $Dir 'local.json'), (($local | ConvertTo-Json) + "`n"), $utf8)
}

function Copy-Staged([string]$Rel, [string]$Staged) {
  $src = Join-Path (Join-Path $repo 'app') $Rel
  if (Test-Path -LiteralPath $src -PathType Container) {
    Copy-Item -LiteralPath $src -Destination $Staged -Recurse -Force
    Resolve-LinkedFiles $src $Staged
    # herdr-app writes its own gpui-kit.d.ts / jsconfig.json into mod folders;
    # the mods' tests are not part of what gets installed.
    Get-ChildItem -LiteralPath $Staged -Recurse -File -Force |
      Where-Object { $_.Name -eq 'gpui-kit.d.ts' -or $_.Name -eq 'jsconfig.json' -or $_.Name -like '*.test.js' } |
      Remove-Item -Force
    if ((Split-Path -Leaf $Rel) -eq 'agent-usage') { Write-LocalJson $Staged }
  }
  else {
    Copy-Item -LiteralPath $src -Destination $Staged -Force
  }
}

function Invoke-ModChecks {
  if (-not (Test-HerdrApp)) {
    Say 'herdr-app is not on PATH: skipped `herdr-app check` (run it on each installed mod folder yourself)'
    return $true
  }
  $ok = $true
  foreach ($rel in Get-Sources) {
    if (-not $rel.StartsWith('mods')) { continue }
    # Out-Host keeps the check's output out of this function's return value.
    & herdr-app check (Join-Path $AppHome $rel) | Out-Host
    if ($LASTEXITCODE -ne 0) { $ok = $false }
  }
  return $ok
}

# Don't pull a layout out from under the window: go back to main first.
function Invoke-LeaveLayout {
  if (-not (Test-HerdrApp)) { return }
  try {
    $status = (& herdr-app status 2>$null) -join "`n"
    if ($status -match '"layout":\s*"agent-usage') {
      # The flag form: quotes in a JSON argument do not survive every PowerShell version.
      & herdr-app do layout.switch --name main | Out-Null
    }
  }
  catch { }
}

function Invoke-Install {
  if (-not $Machine) {
    Die 'install needs -Machine <name>: the herdr machine your agents run on (Settings, Machines). usagebar does not run on Windows.'
  }
  Invoke-Preflight
  if (-not (Test-Path -LiteralPath $StateDir)) { New-Item -ItemType Directory -Path $StateDir -Force | Out-Null }

  # Each entry is a final target, its same-directory staged copy and backup.
  # State 0 is untouched, 1 has a backup, and 2 is a newly created target.
  $entries = @()
  foreach ($rel in Get-Sources) {
    $dst = Join-Path $AppHome $rel
    $entry = [pscustomobject]@{ Rel = $rel; Target = $dst; Staged = "$dst.tmp.$PID"; Backup = "$dst.prev.$PID"; State = 0 }
    if ((Test-Path -LiteralPath $entry.Staged) -or (Test-Path -LiteralPath $entry.Backup)) {
      Die "staging or backup path already exists for $dst"
    }
    $entries += $entry
  }

  try {
    foreach ($e in $entries) {
      $parent = Split-Path -Parent $e.Target
      if (-not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Path $parent -Force | Out-Null }
      Copy-Staged $e.Rel $e.Staged
    }
    foreach ($e in $entries) {
      if (Test-Path -LiteralPath $e.Target) {
        Move-Item -LiteralPath $e.Target -Destination $e.Backup
        $e.State = 1
      }
      else { $e.State = 2 }
      Move-Item -LiteralPath $e.Staged -Destination $e.Target
    }
    if (-not (Invoke-ModChecks)) {
      Invoke-LeaveLayout
      Die 'herdr-app check failed; rolled back this attempt'
    }
    [System.IO.File]::WriteAllLines($manifest, [string[]]@($entries | ForEach-Object { $_.Target }), $utf8)
  }
  catch {
    for ($i = $entries.Count - 1; $i -ge 0; $i--) {
      $e = $entries[$i]
      try {
        if ($e.State -ge 1 -and (Test-Path -LiteralPath $e.Target)) { Remove-Item -LiteralPath $e.Target -Recurse -Force }
        if ($e.State -eq 1) { Move-Item -LiteralPath $e.Backup -Destination $e.Target }
        if (Test-Path -LiteralPath $e.Staged) { Remove-Item -LiteralPath $e.Staged -Recurse -Force }
      }
      catch { Write-Host "herdr-app-install: could not restore $($e.Target); a previous install may remain at $($e.Backup)" }
    }
    throw
  }

  foreach ($e in $entries) {
    if (Test-Path -LiteralPath $e.Backup) {
      try { Remove-Item -LiteralPath $e.Backup -Recurse -Force }
      catch { Say "installed successfully; old backup remains at $($e.Backup)" }
    }
  }
  Say "installed (recorded in $manifest):"
  foreach ($e in $entries) { Write-Host "  $($e.Target)" }
  Say "the panel shows usage from machine '$Machine' (usagebar must be installed there: scripts/herdr-app-install.sh install-host)"
  Say 'switch to it: herdr-app do layout.switch --name agent-usage'
  Say 'back to stock: herdr-app do layout.switch --name main'
}

function Invoke-Uninstall {
  if (-not (Test-Path -LiteralPath $manifest)) { Die "nothing recorded in $manifest" }
  Invoke-LeaveLayout
  $modsPrefix = Join-Path (Join-Path $AppHome 'mods') 'agent-usage'
  $layoutsPrefix = Join-Path (Join-Path $AppHome 'layouts') 'agent-usage'
  $ignoreCase = [System.StringComparison]::OrdinalIgnoreCase
  foreach ($path in @(Get-Recorded)) {
    if ($path.StartsWith($modsPrefix, $ignoreCase) -or $path.StartsWith($layoutsPrefix, $ignoreCase)) {
      if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Recurse -Force }
    }
    else { Write-Host "  skipping unexpected manifest entry $path" }
  }
  Remove-Item -LiteralPath $manifest -Force
  Say 'removed.'
}

function Invoke-Status {
  Write-Host "herdr-app home: $AppHome"
  $recorded = @(Get-Recorded)
  if ($recorded.Count -gt 0) {
    Write-Host 'installed:'
    foreach ($path in $recorded) { Write-Host "  $path" }
    $localJson = Join-Path (Join-Path (Join-Path $AppHome 'mods') 'agent-usage') 'local.json'
    if (Test-Path -LiteralPath $localJson) {
      Write-Host "local.json:     $(([System.IO.File]::ReadAllText($localJson) -replace '\s+', ' ').Trim())"
    }
  }
  else { Write-Host 'installed:      nothing' }
}

try {
  switch ($Command) {
    'install' { Invoke-Install }
    'uninstall' { Invoke-Uninstall }
    'status' { Invoke-Status }
    default {
      Write-Host 'usage: herdr-app-install.ps1 install -Machine <name> | uninstall | status'
      exit 2
    }
  }
}
catch {
  [Console]::Error.WriteLine($_.Exception.Message)
  exit 1
}
