param([switch]$Uninstall, [string]$KMonad)
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$task = "KMonadDeviceManager-$($identity.User.Value)"
$dir = Join-Path $env:LOCALAPPDATA 'kmonad-device-manager\bin'
$binary = Join-Path $dir 'kmonad-device-manager.exe'
$launcher = Join-Path $dir 'start.ps1'
$existing = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
$engines = Join-Path (Split-Path $dir) 'lib\kmonad-device-manager\engines'
if ($Uninstall) {
    if ($existing) {
        Stop-ScheduledTask -TaskName $task
        Unregister-ScheduledTask -TaskName $task -Confirm:$false
    }
    foreach ($entry in (Get-ChildItem -LiteralPath $engines -Directory -ErrorAction SilentlyContinue)) {
        if ($entry.Name -match '^[a-f0-9]{64}$' -and !$entry.LinkType -and (Test-Path (Join-Path $entry.FullName 'engine.lock'))) {
            foreach ($file in 'kmonad.exe','LICENSE','engine.lock') {
                $item = Join-Path $entry.FullName $file
                if (Test-Path -LiteralPath $item) { Remove-Item -LiteralPath $item }
            }
        }
    }
    foreach ($path in $binary, $launcher) {
        if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path }
    }
    return
}
$config = Join-Path $env:APPDATA 'kmonad-device-manager\configs'
if (Test-Path (Join-Path $PSScriptRoot 'go.mod')) {
    if (!$KMonad) { $KMonad = 'kmonad.exe' }
    $config = Join-Path $env:APPDATA 'kmonad'
} else {
    $engine = @(Get-Item (Join-Path $PSScriptRoot 'lib\kmonad-device-manager\engines\*\kmonad.exe'))
    if ($engine.Count -ne 1) { throw 'Expected one bundled engine' }
    $hash = (Get-FileHash -LiteralPath $engine[0].FullName).Hash.ToLowerInvariant()
    if ($hash -ne $engine[0].Directory.Name) { throw 'Bundled engine integrity failure' }
    $target = Join-Path $engines $hash
    New-Item -Type Directory -Force -Path $target | Out-Null
    foreach ($file in 'engine.lock','LICENSE','kmonad.exe') {
        $dest = Join-Path $target $file
        if ($file -eq 'kmonad.exe' -and (Test-Path $dest) -and (Get-FileHash $dest).Hash -eq $hash) { continue }
        Copy-Item -LiteralPath (Join-Path $engine[0].DirectoryName $file) -Destination $dest -Force
    }
}
$command = 'Remove-Item Env:KMONAD_COMMAND -ErrorAction SilentlyContinue'
if ($KMonad) {
    $kmonadPath = (Get-Command $KMonad -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    $escapedKMonad = $kmonadPath.Replace("'", "''")
    $command = "`$env:KMONAD_COMMAND = '$escapedKMonad'"
}
New-Item -ItemType Directory -Force -Path $dir, $config | Out-Null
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
@(
    $command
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
