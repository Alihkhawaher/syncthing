# Makes a release of this fork on GitHub: builds syncthing.exe and sttray.exe stamped with the
# version, signs them, makes the zip and the setup program from the signed files, signs the setup, tags
# main and publishes the release with that version's CHANGELOG.md section.
#
#   pwsh -File tray\tools\release-fork.ps1 -Version v2.2.0-win.1            # build, tag, publish
#   pwsh -File tray\tools\release-fork.ps1 -Version v2.2.0-win.1 -DryRun    # build and sign only, from any branch
#
# Before running: add "## <version> (<date>)" with its changes to CHANGELOG.md, commit and push.
# Needs Go, a MinGW gcc (CGO for SQLite), Technlov's signing tool ($signing) and the GitHub CLI signed in. Output: bin\release\<version>\.
param(
    [Parameter(Mandatory)] [string] $Version,
    [switch] $DryRun
)
$ErrorActionPreference = 'Stop'
# The repository root, two levels above this script (tray\tools).
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
Set-Location $root

if ($Version -notmatch '^v\d+\.\d+\.\d+-win\.\d+$') {
    throw "Version must look like v2.2.0-win.1 (upstream release, then -win.<n>), got '$Version'"
}

$gh = 'C:\Program Files\GitHub CLI\gh.exe'
if (-not (Test-Path $gh)) { $gh = 'gh' }

function Invoke-Checked {
    param([string] $What, [scriptblock] $Run)
    $out = & $Run 2>&1
    if ($LASTEXITCODE -ne 0) { throw "$What failed:`n$($out -join "`n")" }
    $out
}

# Signs with Technlov's certificate and checks the result. Signing changes the file, so it comes before
# zipping, embedding and checksums.
$signing = 'C:\Developments\Tools\signing\signing.py'
if (-not (Test-Path $signing)) { throw "No ${signing}: releases are always signed." }
function Set-Signed {
    param([string[]] $Files)
    Invoke-Checked 'signing' { python $signing sign @Files } | Out-Null
    Invoke-Checked 'signature check' { python $signing verify @Files } | Write-Host
}

function Assert-Details { # the maker's name is in the file, so Windows' own questions show it
    param([string] $File)
    $maker = (Get-Item $File).VersionInfo.CompanyName
    if ($maker -ne 'Technlov') { throw "$(Split-Path $File -Leaf): its file details name '$maker', not Technlov." }
}

# --- the changelog section is required ---
$lines = Get-Content CHANGELOG.md -Encoding utf8
$start = -1
for ($i = 0; $i -lt $lines.Count; $i++) {
    if ($lines[$i] -match "^## $([regex]::Escape($Version))(\s|$)") { $start = $i; break }
}
if ($start -lt 0) { throw "CHANGELOG.md has no '## $Version' section: write what changed first." }
$end = $lines.Count
for ($i = $start + 1; $i -lt $lines.Count; $i++) {
    if ($lines[$i] -match '^## ') { $end = $i; break }
}
$section = ($lines[($start + 1)..($end - 1)] -join "`n").Trim()
if (-not $section) { throw "The '## $Version' section in CHANGELOG.md is empty." }

# --- the tree must be exactly what is on GitHub's main (a dry run: committed, on any branch) ---
$branch = (Invoke-Checked 'git branch' { git rev-parse --abbrev-ref HEAD }).Trim()
if ($branch -ne 'main' -and -not $DryRun) { throw "Releases are made from main, not '$branch'." }
if (Invoke-Checked 'git status' { git status --porcelain --untracked-files=no }) {
    throw 'Uncommitted changes: commit and push them first.'
}
$head = (git rev-parse HEAD).Trim()
if (-not $DryRun) {
    Invoke-Checked 'git fetch' { git fetch -q origin main --tags } | Out-Null
    if ($head -ne (git rev-parse origin/main).Trim()) { throw 'main is not the same as origin/main: push (or pull) first.' }
}
if (git tag -l $Version) { throw "Tag $Version already exists." }

# --- build ---
$out = Join-Path $root "bin\release\$Version"
New-Item -ItemType Directory -Force $out | Out-Null
Get-ChildItem $out | Remove-Item -Force

# The icon and the file details (git-ignored .syso files the builds below pick up).
Invoke-Checked 'icon and file details' { go run -C tray ./tools/resources -version $Version } | Out-Null

Write-Host "Building syncthing.exe $Version ..."
$env:CGO_ENABLED = '1'
# An older MinGW aims at Windows XP by default; SQLite needs functions of Windows 7 or later.
$env:CGO_CFLAGS = '-O2 -g -D_WIN32_WINNT=0x0601'
$env:VERSION = $Version
# Neutral build stamp: without these, build.go records this PC's name and Windows user in the binary
# (shown by `syncthing --version` and in usage reports).
$env:BUILD_HOST = 'technlov'
$env:BUILD_USER = 'build'
Push-Location (Join-Path $root 'engine') # Syncthing's own tree; its build tool works from there
try {
    Invoke-Checked 'syncthing build' { go run build.go -no-upgrade build syncthing } | Out-Null
    Move-Item -Force syncthing.exe (Join-Path $out 'syncthing.exe')
} finally {
    Remove-Item Env:VERSION, Env:BUILD_HOST, Env:BUILD_USER, Env:CGO_CFLAGS
    Pop-Location
}
$stver = (& (Join-Path $out 'syncthing.exe') --version) -join ' '
if ($stver -notmatch [regex]::Escape($Version)) { throw "syncthing.exe reports '$stver', not $Version" }
if ($stver -match [regex]::Escape($env:COMPUTERNAME)) { throw "syncthing.exe carries this PC's name: '$stver'" }

Write-Host "Building sttray.exe $Version ..."
$ldflags = "-H windowsgui -s -w -X github.com/Alihkhawaher/syncthing/tray/internal/app.version=$Version"
Invoke-Checked 'sttray build' {
    go build -C tray -trimpath -ldflags $ldflags -o (Join-Path $out 'sttray.exe') ./cmd/sttray
} | Out-Null
Assert-Details (Join-Path $out 'syncthing.exe')
Assert-Details (Join-Path $out 'sttray.exe')
Set-Signed (Join-Path $out 'syncthing.exe'), (Join-Path $out 'sttray.exe')

Copy-Item LICENSE, CHANGELOG.md $out
@"
Technlov Sync $Version, built on Syncthing (https://syncthing.net, MPL-2.0)
Source code: https://github.com/Alihkhawaher/syncthing

Install
  1. Extract this zip into the folder that should hold the programs and settings,
     for example C:\Programs\Syncthing.
  2. Run:  sttray.exe install
     It copies both programs into bin\, keeps this PC's settings in local\<PC name>\,
     adds Technlov Sync to your start-up list (no admin rights) and starts it.
     If SyncTrayzor is running, it is closed and its start-up is turned off.

Easier: TechnlovSync-Setup-<version>.exe from the same release page does all of this in a window.

Update: extract the new zip over the old one and run  sttray.exe install  again.
Remove: Settings > Apps > Technlov Sync > Uninstall, or  bin\sttray.exe uninstall
        (--purge also removes this PC's settings and logs)

Syncthing's own configuration and database (%LOCALAPPDATA%\Syncthing) are never touched.
The programs are signed with Technlov's own certificate, which Windows doesn't know: SmartScreen may ask
once ("More info", "Run anyway"). How to check a file: https://technlov.com/verify
What changed: CHANGELOG.md
"@ | Set-Content (Join-Path $out 'README.txt') -Encoding utf8

$zip = Join-Path $out "technlov-sync-$Version-windows-amd64.zip"
Compress-Archive -Path (Join-Path $out '*') -DestinationPath $zip -CompressionLevel Optimal

# The setup program: the same two programs inside, in a zip the setup build embeds.
Write-Host "Building the setup program ..."
$setup = Join-Path $out "TechnlovSync-Setup-$Version.exe"
# The committed setup_payload.zip is an empty placeholder: swap in the real one for the build only.
$payload = Join-Path $root 'tray\cmd\setup\setup_payload.zip'
$placeholder = [IO.File]::ReadAllBytes($payload)
Compress-Archive -Path (Join-Path $out 'sttray.exe'), (Join-Path $out 'syncthing.exe') -DestinationPath $payload -Force
try {
    Invoke-Checked 'setup build' {
        go build -C tray -trimpath -ldflags $ldflags -o $setup ./cmd/setup
    } | Out-Null
} finally {
    [IO.File]::WriteAllBytes($payload, $placeholder)
}
Assert-Details $setup
Set-Signed $setup

$sums = Join-Path $out 'sha256sums.txt'
Get-ChildItem $out -File | Where-Object Name -in 'syncthing.exe', 'sttray.exe', (Split-Path $zip -Leaf), (Split-Path $setup -Leaf) |
    ForEach-Object { "{0}  {1}" -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower(), $_.Name } |
    Set-Content $sums -Encoding ascii

$notes = @"
$section

---

**Install or update:** download ``TechnlovSync-Setup-$Version.exe`` (Windows 10 1709 or later, 64-bit) and
run it: choose the folder and the icons, then Install. No admin rights needed; it updates an existing
install in place and keeps its settings. Uninstall from Settings > Apps.

Or the zip, ``technlov-sync-$Version-windows-amd64.zip``: extract it into the folder that should hold the
programs and settings and run ``sttray.exe install``. Details:
[tray/README.md](https://github.com/Alihkhawaher/syncthing/blob/$Version/tray/README.md#install-and-uninstall).

Built from ``$($head.Substring(0, 10))`` on Syncthing $($Version -replace '-win\.\d+$', ''). Checksums: ``sha256sums.txt``.
Signed with Technlov's own certificate, which Windows doesn't know, so SmartScreen may ask once:
[how to check a file](https://technlov.com/verify).
"@
$notesFile = Join-Path $out 'notes.md'
Set-Content $notesFile $notes -Encoding utf8

if ($DryRun) {
    Write-Host "`nDry run: built in $out; nothing tagged or published. Release notes:`n"
    Write-Host $notes
    return
}

Invoke-Checked 'git tag' { git tag -a $Version -m "Syncthing fork $Version" } | Out-Null
Invoke-Checked 'git push tag' { git push -q origin $Version } | Out-Null
Invoke-Checked 'gh release create' {
    & $gh release create $Version $setup $zip $sums --repo Alihkhawaher/syncthing --verify-tag --latest `
        --title "Technlov Sync $Version" --notes-file $notesFile
} | Out-Null
Write-Host "Published: https://github.com/Alihkhawaher/syncthing/releases/tag/$Version"
