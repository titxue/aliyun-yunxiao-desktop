param(
  [switch]$SyncUI
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

if ($SyncUI) {
  $pluginUi = Join-Path (Split-Path -Parent $root) 'aliyun-yunxiao-plugin\ui\dist\sidecar.html'
  if (Test-Path $pluginUi) {
    Copy-Item -Force $pluginUi (Join-Path $root 'web\index.html')
    Write-Host "[build] Synced UI from $pluginUi"
  }
}

if (-not (Get-Command go -ErrorAction SilentlyContinue) -and (Test-Path 'C:\Program Files\Go\bin\go.exe')) {
  $env:PATH = "C:\Program Files\Go\bin;$env:PATH"
}

New-Item -ItemType Directory -Force -Path '.\dist' | Out-Null
go build -ldflags="-H windowsgui -s -w" -o '.\dist\yunxiao-desktop.exe' .
$item = Get-Item '.\dist\yunxiao-desktop.exe'
Write-Host ("[build] Built {0} ({1:N2} MB)" -f $item.FullName, ($item.Length / 1MB))
