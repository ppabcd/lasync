# Builds LaSync for Windows: the Go core (lansync.exe) + the WPF UI (LaSync.exe).
# Output: bin\LaSync-win\  (LaSync.exe + lansync.exe). Needs Go 1.26+ and the .NET 10 SDK.
#
#   powershell -ExecutionPolicy Bypass -File app\windows\build.ps1            # build only
#   powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 -Install   # + install
#   powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 -Release   # installer for users
#
# -Release builds a self-contained LaSync.exe (no .NET runtime needed on the user's PC) and
# packs it with installer.iss into bin\release\LaSync-<version>-windows-setup.exe. Needs Inno
# Setup 6 (ISCC.exe on PATH or in its default folder).
#
# -Install copies to %LOCALAPPDATA%\Programs\LaSync (a fixed path, so the firewall permission
# survives rebuilds) and creates a Start Menu shortcut.
param([switch]$Install, [switch]$Release)
$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..\..')
$out = Join-Path $root 'bin\LaSync-win'

$ver = ([xml](Get-Content (Join-Path $PSScriptRoot 'LaSync.csproj'))).Project.PropertyGroup.Version | Where-Object { $_ } | Select-Object -First 1

Write-Host "• Go core $ver"
Push-Location $root
go build -trimpath -ldflags "-s -w -X lansync/internal/core.Version=$ver" -o bin\lansync.exe .\cmd\lansync
if ($LASTEXITCODE) { throw 'go build failed' }
Pop-Location

Write-Host '• WPF'
$pub = @('-p:PublishSingleFile=true', '--self-contained', "$($Release.IsPresent)".ToLower())
if ($Release) { $pub += @('-p:IncludeNativeLibrariesForSelfExtract=true', '-p:EnableCompressionInSingleFile=true') }
if (Test-Path $out) { Remove-Item $out -Recurse -Force }
dotnet publish (Join-Path $PSScriptRoot 'LaSync.csproj') -c Release -r win-x64 @pub -o $out
if ($LASTEXITCODE) { throw 'dotnet publish failed' }
# The core sits next to LaSync.exe, never inside the single-file bundle.
Copy-Item (Join-Path $root 'bin\lansync.exe') $out -Force
Write-Host "✅ $(Join-Path $out 'LaSync.exe')"

if ($Install) {
    $dest = Join-Path $env:LOCALAPPDATA 'Programs\LaSync'
    Get-Process LaSync, lansync -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dest*" } | Stop-Process -Force
    Start-Sleep -Milliseconds 500
    New-Item -ItemType Directory -Force $dest | Out-Null
    Copy-Item "$out\*" $dest -Recurse -Force
    $lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'LaSync.lnk'
    $s = (New-Object -ComObject WScript.Shell).CreateShortcut($lnk)
    $s.TargetPath = Join-Path $dest 'LaSync.exe'
    $s.WorkingDirectory = $dest
    $s.Save()
    Write-Host "✅ installed in $dest (Start Menu: LaSync)"
}

if ($Release) {
    $iscc = (Get-Command ISCC.exe -ErrorAction SilentlyContinue).Source
    if (-not $iscc) { $iscc = Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe' }
    if (-not (Test-Path $iscc)) { $iscc = Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe' }
    if (-not (Test-Path $iscc)) { throw 'Inno Setup 6 not found (winget install JRSoftware.InnoSetup)' }
    & $iscc "/DAppVersion=$ver" "/DSourceDir=$out" (Join-Path $PSScriptRoot 'installer.iss')
    if ($LASTEXITCODE) { throw 'ISCC failed' }
    Write-Host "✅ $(Join-Path $root "bin\release\LaSync-$ver-windows-setup.exe")"
}
