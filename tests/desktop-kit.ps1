param([string]$Version)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:RUNNER_TEMP "kit test $([guid]::NewGuid())"
$env:LOCALAPPDATA = Join-Path $root 'local'
$env:APPDATA = Join-Path $root 'roaming'
$config = Join-Path $env:APPDATA 'kmonad\keep.kbd'
$bin = Join-Path $env:LOCALAPPDATA 'kmonad-device-manager\bin\kmonad-device-manager.exe'
$launcher = Join-Path (Split-Path $bin) 'start.ps1'
# Keep Task Scheduler untouched. Use its real constructors, intercept the
# registration boundary, and verify the exact action and user principal.
$state = @{ registered = $false; running = $false }
function Get-ScheduledTask { if ($state.registered) { return $true } }
function Stop-ScheduledTask { $state.running = $false }
function Unregister-ScheduledTask { $state.registered = $false }
function Register-ScheduledTask {
    param($TaskName, $Action, $Trigger, $Principal, $Settings, [switch]$Force)
    if ($state.running -or !$Action.Arguments.Contains($launcher) -or
        $Principal.LogonType -ne 'Interactive' -or $Principal.RunLevel -ne 'Limited' -or
        !$Trigger -or !$Settings -or !$TaskName) { throw 'Invalid task registration' }
    $state.registered = $true
}
function Start-ScheduledTask {
    if (!$state.registered) { throw 'Missing task' }
    $state.running = $true
}
try {
    New-Item -Type Directory -Path (Split-Path $config) -Force | Out-Null
    Set-Content -LiteralPath $config -Value preserved
    foreach ($build in 'previous', $Version) {
        $archive = Get-Item "kits/*-$build-*.zip"
        $checksum = (Get-Content "$($archive.FullName).sha256").Split(' ')[0]
        if ((Get-FileHash $archive.FullName).Hash -ne $checksum) { throw 'Archive checksum mismatch' }
        Expand-Archive -LiteralPath $archive.FullName -DestinationPath $root
        $installer = Join-Path $root "$($archive.BaseName)\install-windows.ps1"
        if ($build -eq 'previous') { & $installer -KMonad "$env:SystemRoot\System32\where.exe" }
        else { & $installer }
        $private = Get-Item (Join-Path $env:LOCALAPPDATA 'kmonad-device-manager\lib\kmonad-device-manager\engines\*\kmonad.exe')
        & $private.FullName --version
        if ($LASTEXITCODE -ne 0) { throw 'Bundled engine unavailable' }
        if (!$state.running -or (& $bin --version --json | ConvertFrom-Json).version -ne $build) { throw 'Incorrect installed version' }
        $null = [scriptblock]::Create((Get-Content -LiteralPath $launcher -Raw))
    }
    & $installer -Uninstall
    & $installer -Uninstall
    if ((Test-Path $private.FullName) -or $state.registered -or $state.running -or (Test-Path $bin) -or (Test-Path $launcher) -or
        (Get-Content $config) -ne 'preserved') { throw 'Uninstall failed' }
} finally {
    Remove-Item -LiteralPath $root -Recurse -Force
}
