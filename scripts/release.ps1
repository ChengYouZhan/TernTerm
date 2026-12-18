<#
.SYNOPSIS
    Build and package Ternterm for Windows (x64), optionally tagging and uploading to GitHub Releases.

.EXAMPLE
    .\scripts\release.ps1                     # Build using version in wails.json
    .\scripts\release.ps1 -Version 1.0.0      # Sync version to 1.0.0 and build
    .\scripts\release.ps1 -Version 1.0.0 -Tag # Also move/create git tag v1.0.0
    .\scripts\release.ps1 -Version 1.0.0 -Upload # Upload zip to existing/draft GitHub release (requires gh CLI)
#>
param(
    [string]$Version = "",
    [switch]$SkipTests,
    [switch]$Tag,
    [switch]$Upload
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
Set-Location $Root

# Resolve version from wails.json if not provided.
$wailsJsonPath = Join-Path $Root "wails.json"
$wailsRaw = Get-Content $wailsJsonPath -Raw
if (-not $Version) {
    if ($wailsRaw -match '"productVersion"\s*:\s*"([^"]+)"') {
        $Version = $Matches[1]
    } else {
        throw "Could not detect productVersion in wails.json; pass -Version X.Y.Z"
    }
}
$Version = $Version.TrimStart('v')
$TagName = "v$Version"
Write-Host "==> Releasing Ternterm $TagName (windows/amd64)" -ForegroundColor Cyan

# Keep wails.json and internal/version/version.go in sync.
$wailsUpdated = $wailsRaw -replace '"productVersion"\s*:\s*"[^"]+"', "`"productVersion`": `"$Version`""
if ($wailsUpdated -ne $wailsRaw) {
    Set-Content -Path $wailsJsonPath -Value $wailsUpdated -NoNewline
    Write-Host "Updated wails.json -> $Version"
}
$verGoPath = Join-Path $Root "internal\version\version.go"
$verGoRaw = Get-Content $verGoPath -Raw
$verGoUpdated = $verGoRaw -replace 'Version\s*=\s*"[^"]+"', "Version   = `"$Version`""
if ($verGoUpdated -ne $verGoRaw) {
    Set-Content -Path $verGoPath -Value $verGoUpdated -NoNewline
    Write-Host "Updated internal/version/version.go -> $Version"
}

if (-not $SkipTests) {
    Write-Host "==> Running Go tests & vet..." -ForegroundColor Cyan
    go test ./internal/...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    go vet ./internal/...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

$Commit = (git rev-parse --short HEAD).Trim()
$BuildTime = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
$LdFlags = "-X ternterm/internal/version.Version=$Version -X ternterm/internal/version.Commit=$Commit -X ternterm/internal/version.BuildTime=$BuildTime"

# The console CLI ships next to the GUI: the MCP server finds it there and
# tells agents its path (internal/mcp/instructions.go detectCLIPath). It is
# built first, into build\cli, because `wails build -clean` empties build\bin
# and the installer (build/windows/installer/project.nsi) packs it from there.
$CliBuild = Join-Path $Root "build\cli\ternterm-cli.exe"
Write-Host "==> Building ternterm-cli..." -ForegroundColor Cyan
$env:GOOS = "windows"; $env:GOARCH = "amd64"
go build -trimpath -ldflags "-s -w $LdFlags" -o $CliBuild ./cmd/ternterm-cli
$buildExit = $LASTEXITCODE
Remove-Item Env:GOOS, Env:GOARCH
if ($buildExit -ne 0) { exit $buildExit }

# The installer needs NSIS (makensis). CI must build it; a local run without
# NSIS only warns and skips the installer.
$WithInstaller = [bool](Get-Command makensis -ErrorAction SilentlyContinue)
if (-not $WithInstaller) {
    if ($env:CI) { throw "makensis (NSIS) not found; it is needed for the installer" }
    Write-Host "makensis not found: skipping the installer" -ForegroundColor Yellow
}

Write-Host "==> Building Windows binary with wails build..." -ForegroundColor Cyan
if ($WithInstaller) {
    wails build -clean -nsis -ldflags $LdFlags
} else {
    wails build -clean -ldflags $LdFlags
}
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$Bin = Join-Path $Root "build\bin"
$ExePath = Join-Path $Bin "ternterm.exe"
if (-not (Test-Path $ExePath)) {
    throw "Expected binary not found: $ExePath"
}
$CliPath = Join-Path $Bin "ternterm-cli.exe"
Copy-Item -Force $CliBuild $CliPath

function Write-Sum([string]$File) {
    $hash = (Get-FileHash -Algorithm SHA256 $File).Hash.ToLower()
    "$hash  $(Split-Path -Leaf $File)" | Set-Content -Path "$File.sha256" -Encoding ascii
    Write-Host "SHA256 $(Split-Path -Leaf $File): $hash" -ForegroundColor Green
}

# Versioned names are what the in-app updater downloads (internal/updater
# matches them exactly). The versionless copies back the permanent
# .../releases/latest/download/<name> links on the website and in the README.
$OutZip = Join-Path $Bin "Ternterm-$Version-windows-amd64.zip"
Write-Host "==> Packaging $OutZip" -ForegroundColor Cyan
Compress-Archive -Force -Path $ExePath, $CliPath, (Join-Path $Root "LICENSE"), (Join-Path $Root "NOTICE") -DestinationPath $OutZip
Write-Sum $OutZip
$Assets = @($OutZip, "$OutZip.sha256")

$PortableZip = Join-Path $Bin "Ternterm-windows-x64-portable.zip"
Copy-Item -Force $OutZip $PortableZip
Write-Sum $PortableZip
$Assets += @($PortableZip, "$PortableZip.sha256")

if ($WithInstaller) {
    $Built = Get-ChildItem $Bin -Filter "*-installer.exe" | Select-Object -First 1
    if (-not $Built) { throw "wails -nsis produced no installer in $Bin" }
    $Setup = Join-Path $Bin "Ternterm-$Version-windows-amd64-setup.exe"
    Move-Item -Force $Built.FullName $Setup
    Write-Sum $Setup
    $SetupLatest = Join-Path $Bin "Ternterm-windows-x64-setup.exe"
    Copy-Item -Force $Setup $SetupLatest
    Write-Sum $SetupLatest
    $Assets += @($Setup, "$Setup.sha256", $SetupLatest, "$SetupLatest.sha256")
}

if ($Tag) {
    Write-Host "==> Tagging $TagName (local)..." -ForegroundColor Cyan
    git tag -f $TagName
    Write-Host "Run 'git push origin main && git push -f origin $TagName' when ready to push." -ForegroundColor Yellow
}

if ($Upload) {
    if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
        throw "GitHub CLI (gh) is required for -Upload. Install it or upload $OutZip manually on GitHub."
    }
    Write-Host "==> Uploading assets to GitHub Release $TagName..." -ForegroundColor Cyan
    gh release view $TagName 2>$null | Out-Null
    if ($LASTEXITCODE -ne 0) {
        $notesArgs = @()
        $notesFile = Join-Path $Root "build\bin\RELEASE_NOTES.md"
        if (Test-Path $notesFile) { $notesArgs = @("--notes-file", $notesFile) }
        gh release create $TagName @Assets --title "Ternterm $TagName" --draft @notesArgs
    } else {
        gh release upload $TagName @Assets --clobber
    }
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    Write-Host "Uploaded to $TagName! Other OS builds can be uploaded to the same release with --clobber." -ForegroundColor Green
}

Write-Host "==> Done: $OutZip" -ForegroundColor Green
