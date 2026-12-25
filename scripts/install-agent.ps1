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

$Asset = "pfc-agent-windows-amd64.exe"
$Base = "https://github.com/$Repo/releases/latest/download"
Write-Host "Downloading pfc-agent.exe..."
$Tmp = "$BinPath.download"
Invoke-WebRequest -Uri "$Base/$Asset" -OutFile $Tmp -UseBasicParsing
$SumsFile = "$BinPath.checksums"
Invoke-WebRequest -Uri "$Base/checksums.txt" -OutFile $SumsFile -UseBasicParsing
$Line = Get-Content $SumsFile | Where-Object { ($_ -split '\s+')[1] -eq $Asset }
Remove-Item $SumsFile -Force
if (-not $Line -or (Get-FileHash $Tmp -Algorithm SHA256).Hash -ne ($Line -split '\s+')[0]) {
    Remove-Item $Tmp -Force
    throw "Checksum verification failed for $Asset"
}
Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
Stop-Process -Name "pfc-agent" -Force -ErrorAction SilentlyContinue
Move-Item -Path $Tmp -Destination $BinPath -Force

$Cfg = @{
    server_url = $ServerUrl
    auth_token = $Token
    vm_name = $VmName
    interval_s = 3
    ttl_seconds = 10
    enabled = $true
} | ConvertTo-Json

[System.IO.File]::WriteAllText($CfgPath, $Cfg, (New-Object System.Text.UTF8Encoding($false)))
# The file holds the token: SYSTEM and Administrators only.
icacls $CfgPath /inheritance:r /grant:r "*S-1-5-18:F" "*S-1-5-32-544:F" | Out-Null

$Action = New-ScheduledTaskAction -Execute $BinPath -Argument "-config `"$CfgPath`""
$Trigger = New-ScheduledTaskTrigger -AtStartup
$Principal = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
$Settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)

Register-ScheduledTask -TaskName $TaskName -Action $Action -Trigger $Trigger -Principal $Principal -Settings $Settings -Force | Out-Null
Start-ScheduledTask -TaskName $TaskName

Write-Host "PFC Agent installed and started as '$TaskName' reporting to $ServerUrl."
