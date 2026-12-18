param([switch]$Uninstall, [string]$KMonad = 'kmonad.exe')
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$task = "KMonadDeviceManager-$($identity.User.Value)"
$dir = Join-Path $env:LOCALAPPDATA 'kmonad-device-manager\bin'
$binary = Join-Path $dir 'kmonad-device-manager.exe'
$launcher = Join-Path $dir 'start.ps1'
$existing = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
if ($Uninstall) {
    if ($existing) {
        Stop-ScheduledTask -TaskName $task
        Unregister-ScheduledTask -TaskName $task -Confirm:$false
    }
    foreach ($path in $binary, $launcher) {
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path }
    }
    return
}
$kmonadPath = (Get-Command $KMonad -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
New-Item -ItemType Directory -Force -Path $dir, (Join-Path $env:APPDATA 'kmonad') | Out-Null
$stage = Join-Path $dir "manager-$([guid]::NewGuid()).exe"
Push-Location $PSScriptRoot
try {
    if (Test-Path -LiteralPath (Join-Path $PSScriptRoot 'go.mod')) {
        go build -trimpath -ldflags '-s -w' -o $stage ./cmd/kmonad-device-manager
        if ($LASTEXITCODE -ne 0) { throw 'Manager build failed' }
    } else {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'bin\kmonad-device-manager.exe') -Destination $stage
    }
    & $stage --version --json | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Manager executable failed its startup check' }
    if ($existing) { Stop-ScheduledTask -TaskName $task }
    Move-Item -LiteralPath $stage -Destination $binary -Force
} finally {
    Pop-Location
    if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage }
}
# Run synchronously so Task Scheduler owns the session and observes failures.
$escapedKMonad = $kmonadPath.Replace("'", "''")
@(
    "`$env:KMONAD_COMMAND = '$escapedKMonad'"
    '& (Join-Path $PSScriptRoot "kmonad-device-manager.exe")'
    'exit $LASTEXITCODE'
) | Set-Content -LiteralPath $launcher -Encoding UTF8
$shell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$action = New-ScheduledTaskAction -Execute $shell -Argument "-NoProfile -NonInteractive -WindowStyle Hidden -File `"$launcher`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $identity.Name
$principal = New-ScheduledTaskPrincipal -UserId $identity.Name -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $task -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
Start-ScheduledTask -TaskName $task
Write-Output "Installed $binary. Run it with --doctor to check readiness."
