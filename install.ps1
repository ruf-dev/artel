# Installs the artel CLI from the latest ruf-dev/artel-bin GitHub release.
# Usage: irm https://raw.githubusercontent.com/ruf-dev/artel-bin/main/install.ps1 | iex
$ErrorActionPreference = "Stop"

$repo = "ruf-dev/artel-bin"
$binary = "artel.exe"

$arch = if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq [System.Runtime.InteropServices.Architecture]::Arm64) { "arm64" } else { "amd64" }

Write-Host "artel: resolving latest release for windows/$arch..."
$release = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest"
$asset = $release.assets | Where-Object { $_.name -like "*_windows_${arch}.zip" } | Select-Object -First 1
if (-not $asset) { throw "artel: no windows/$arch asset in the latest release" }

$installDir = Join-Path $env:LOCALAPPDATA "artel\bin"
New-Item -ItemType Directory -Force -Path $installDir | Out-Null

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("artel-install-" + [guid]::NewGuid())
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
try {
    $zip = Join-Path $tmp $asset.name
    Write-Host "artel: downloading $($asset.name)..."
    Invoke-WebRequest $asset.browser_download_url -OutFile $zip
    Expand-Archive -Force $zip $tmp
    Move-Item -Force (Join-Path $tmp $binary) (Join-Path $installDir $binary)
} finally {
    Remove-Item -Recurse -Force $tmp
}

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$installDir*") {
    [Environment]::SetEnvironmentVariable("Path", "$userPath;$installDir", "User")
    Write-Host "artel: added $installDir to your user PATH (restart the terminal to pick it up)"
}

Write-Host "artel: installed to $(Join-Path $installDir $binary)"
Write-Host "artel: next step — run 'artel login'"
