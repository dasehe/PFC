# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 dasehe

param(
    [string]$ServerUrl = "",
    [string]$Token = "",
    [string]$VmName = $env:COMPUTERNAME,
    [switch]$NoAuth,
    [switch]$Uninstall
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$Repo = "dasehe/PFC"
$InstallDir = "C:\Program Files\PFC"
$BinPath = Join-Path $InstallDir "pfc-agent.exe"
$CfgDir = "C:\ProgramData\PFC"
$CfgPath = Join-Path $CfgDir "agent.json"
$TaskName = "PFC-Agent"

if ($Uninstall) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Stop-Process -Name "pfc-agent" -Force -ErrorAction SilentlyContinue
    Remove-Item -Path $BinPath -Force -ErrorAction SilentlyContinue
    Write-Host "PFC Agent uninstalled."
    exit 0
}

if (-not $ServerUrl) { $ServerUrl = Read-Host "Enter Proxmox PFC Server URL (e.g. http://192.168.1.100:9876)" }
if (-not $NoAuth -and -not $Token) { $Token = Read-Host "Enter PFC Agent Token (leave blank if disabled)" }

New-Item -ItemType Directory -Force -Path $InstallDir, $CfgDir | Out-Null

$Url = "https://github.com/$Repo/releases/latest/download/pfc-agent-windows-amd64.exe"
Write-Host "Downloading pfc-agent.exe..."
Invoke-WebRequest -Uri $Url -OutFile $BinPath

$Cfg = @{
    server_url = $ServerUrl
    auth_token = $Token
    vm_name = $VmName
    interval_s = 3
    ttl_seconds = 10
    enabled = $true
} | ConvertTo-Json

[System.IO.File]::WriteAllText($CfgPath, $Cfg, (New-Object System.Text.UTF8Encoding($false)))

$Action = New-ScheduledTaskAction -Execute $BinPath -Argument "-config `"$CfgPath`""
$Trigger = New-ScheduledTaskTrigger -AtStartup
$Principal = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
$Settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)

Register-ScheduledTask -TaskName $TaskName -Action $Action -Trigger $Trigger -Principal $Principal -Settings $Settings -Force | Out-Null
Start-ScheduledTask -TaskName $TaskName

Write-Host "PFC Agent installed and started as '$TaskName' reporting to $ServerUrl."
