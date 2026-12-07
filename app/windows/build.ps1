# Build Oper untuk Windows: core Go (lansync.exe) + UI WPF (Oper.exe).
# Hasil: bin\Oper-win\  (Oper.exe + lansync.exe). Butuh Go 1.26+ dan .NET 10 SDK.
#
#   powershell -ExecutionPolicy Bypass -File app\windows\build.ps1            # build saja
#   powershell -ExecutionPolicy Bypass -File app\windows\build.ps1 -Install   # + pasang
#
# -Install menyalin ke %LOCALAPPDATA%\Programs\Oper (path tetap, jadi izin firewall tidak
# hilang tiap build ulang) dan membuat shortcut Start Menu.
param([switch]$Install)
$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..\..')
$out = Join-Path $root 'bin\Oper-win'

Write-Host '• core Go'
Push-Location $root
go build -trimpath -ldflags '-s -w' -o bin\lansync.exe .\cmd\lansync
if ($LASTEXITCODE) { throw 'go build gagal' }
Pop-Location

Write-Host '• WPF'
dotnet publish (Join-Path $PSScriptRoot 'Oper.csproj') -c Release -r win-x64 --self-contained false `
    -p:PublishSingleFile=true -o $out
if ($LASTEXITCODE) { throw 'dotnet publish gagal' }
Write-Host "✅ $(Join-Path $out 'Oper.exe')"

if ($Install) {
    $dest = Join-Path $env:LOCALAPPDATA 'Programs\Oper'
    Get-Process Oper, lansync -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dest*" } | Stop-Process -Force
    Start-Sleep -Milliseconds 500
    New-Item -ItemType Directory -Force $dest | Out-Null
    Copy-Item "$out\*" $dest -Recurse -Force
    $lnk = Join-Path ([Environment]::GetFolderPath('Programs')) 'Oper.lnk'
    $s = (New-Object -ComObject WScript.Shell).CreateShortcut($lnk)
    $s.TargetPath = Join-Path $dest 'Oper.exe'
    $s.WorkingDirectory = $dest
    $s.Save()
    Write-Host "✅ terpasang di $dest (Start Menu: Oper)"
}
