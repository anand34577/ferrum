#requires -RunAsAdministrator
<#
.SYNOPSIS
  Stops and removes the "PVECenter" Windows service.

.DESCRIPTION
  Configuration and data under ProgramData\PVECenter are kept by default —
  pass -Purge to also delete them and the installed binary.

.EXAMPLE
  .\uninstall-service.ps1
.EXAMPLE
  .\uninstall-service.ps1 -Purge
#>
[CmdletBinding()]
param(
    [switch]$Purge,
    [string]$InstallDir = (Join-Path $env:ProgramFiles "PVECenter"),
    [string]$DataDir = (Join-Path $env:ProgramData "PVECenter")
)

$ErrorActionPreference = "Stop"

$existing = Get-Service -Name PVECenter -ErrorAction SilentlyContinue
if ($existing) {
    Write-Host "==> Stopping service 'PVECenter'"
    Stop-Service -Name PVECenter -Force -ErrorAction SilentlyContinue
    & sc.exe delete PVECenter | Out-Null
} else {
    Write-Host "==> No 'PVECenter' service registered"
}

if ($Purge) {
    Write-Host "==> Removing $InstallDir and $DataDir"
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $InstallDir
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $DataDir
} else {
    Write-Host "==> Keeping $InstallDir and $DataDir (pass -Purge to remove them)"
}

Write-Host "==> Done."
