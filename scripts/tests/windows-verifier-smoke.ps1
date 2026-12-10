<#
Runs installation, native GUI process control, upgrade and uninstall smoke tests
on a disposable Windows test account. Requires an interactive Windows desktop;
uses only an unfunded public test mnemonic and unreachable local chain endpoints.
#>
param([Parameter(Mandatory=$true)][string]$Installer)
$ErrorActionPreference = 'Stop'
$Installer = (Resolve-Path $Installer).Path
$root = Join-Path ([IO.Path]::GetTempPath()) ('congrid-smoke-' + [guid]::NewGuid())
$originalLocal = $env:LOCALAPPDATA
$originalRoaming = $env:APPDATA
$env:LOCALAPPDATA = Join-Path $root 'Local Unicode 空格'
$env:APPDATA = Join-Path $root 'Roaming'
$install = Join-Path $env:LOCALAPPDATA 'Programs\Congrid Verifier'
$data = Join-Path $env:LOCALAPPDATA 'Congrid\Verifier'
$key = 'congrid-smoke-' + [guid]::NewGuid().ToString('N')
$gui = $null
$cleanupCLI = Join-Path $root 'cleanup-client.exe'
$homeDir = Join-Path $data 'wallet'

Add-Type @'
using System;
using System.Runtime.InteropServices;
public class CongridSmokeUI {
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string cls, string title);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint msg, IntPtr wp, IntPtr lp);
    [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr h, int id);
    [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr h, uint msg, IntPtr wp, IntPtr lp);
}
'@

function Wait-Until([scriptblock]$Condition, [string]$Description, [int]$Seconds=45) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do { if (& $Condition) { return }; Start-Sleep -Milliseconds 250 } while ([DateTime]::UtcNow -lt $deadline)
    throw "Timed out: $Description"
}
function Install-App {
    $p = Start-Process -FilePath $Installer -ArgumentList '--silent','--no-launch' -PassThru -Wait
    if ($p.ExitCode -ne 0) { throw "Installer failed: $($p.ExitCode)" }
}
function Daemons {
    @(Get-Process -Name verifierd -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq (Join-Path $install 'verifierd.exe') })
}
function Click([int]$id) {
    [void][CongridSmokeUI]::PostMessage($script:window, 0x111, [IntPtr]$id, [IntPtr]::Zero)
}

try {
    New-Item -ItemType Directory -Path $root -Force | Out-Null
    Install-App
    foreach ($file in @('verifier-gui.exe','verifierd.exe','content-grid-d.exe','uninstall.exe')) {
        if (!(Test-Path (Join-Path $install $file))) { throw "Missing $file" }
    }
    $cli = Join-Path $install 'content-grid-d.exe'
    Copy-Item $cli $cleanupCLI
    # Public BIP39 test vector. No real wallet or funded account is accessed.
    $phrase = ('abandon ' * 11) + 'about'
    $wallet = $phrase | & $cli keys add $key --recover --no-backup --keyring-backend os --home $homeDir --output json
    if ($LASTEXITCODE -ne 0) { throw 'Test wallet recovery failed' }
    $address = ($wallet | ConvertFrom-Json).address
    if (!$address.StartsWith('congrid1')) { throw 'Invalid test address' }
    New-Item -ItemType Directory -Path (Join-Path $data 'state') -Force | Out-Null
    $sentinel = Join-Path $data 'state\smoke-sentinel.txt'
    [IO.File]::WriteAllText($sentinel, 'retain this state')
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $listener.Start(); $port=$listener.LocalEndpoint.Port; $listener.Stop()
    $config = @{
        grpc_addr='127.0.0.1:1'; listen_addr="127.0.0.1:$port"; verifier_address=$address
        state_dir=(Join-Path $data 'state'); poll_interval_seconds=1
        drand=@{disabled=$true}
        submit=@{binary=$cli; home=$homeDir; node='tcp://127.0.0.1:1'; from=$key; keyring_backend='os'; chain_id='congrid-main'; yes=$true}
    }
    $configPath = Join-Path $data 'config.json'
    [IO.File]::WriteAllText($configPath, ($config | ConvertTo-Json -Depth 10))
    & (Join-Path $install 'verifierd.exe') --config $configPath --check-config
    if ($LASTEXITCODE -ne 0) { throw 'Config validation failed' }
    $gui=Start-Process (Join-Path $install 'verifier-gui.exe') -ArgumentList '--autostart','--minimized' -PassThru
    Wait-Until { $script:window=[CongridSmokeUI]::FindWindow($null,'Congrid Verifier'); $script:window -ne [IntPtr]::Zero } 'GUI window'
    Wait-Until { (Daemons).Count -eq 1 } 'daemon start'
    Add-Type -AssemblyName System.Net.Http
    $http=[Net.Http.HttpClient]::new(); $http.Timeout=[TimeSpan]::FromSeconds(2)
    Wait-Until {
        try {
            $response=$http.GetAsync("http://127.0.0.1:$port/readyz").Result
            $body=$response.Content.ReadAsStringAsync().Result | ConvertFrom-Json
            return [int]$response.StatusCode -eq 503 -and $body.status -eq 'not_ready' -and $body.verifier_address -eq $address
        } catch { return $false }
    } 'not-ready health response'
    Click 204
    Wait-Until { (Daemons).Count -eq 0 } 'graceful stop'
    if ([IO.File]::ReadAllText($sentinel) -ne 'retain this state') { throw 'Lost pending state' }
    Start-Sleep -Milliseconds 600
    Click 203
    Wait-Until { (Daemons).Count -eq 1 } 'GUI restart'
    Start-Sleep -Milliseconds 600
    Click 204
    Wait-Until { (Daemons).Count -eq 0 } 'second stop'
    Start-Sleep -Milliseconds 600
    [void][CongridSmokeUI]::PostMessage($window,0x10,[IntPtr]::Zero,[IntPtr]::Zero)
    if (!$gui.WaitForExit(10000)) { throw 'GUI did not close' }
    $hash=(Get-FileHash $configPath).Hash
    Install-App
    if ((Get-FileHash $configPath).Hash -ne $hash) { throw 'Upgrade modified config' }
    $uninstall=Start-Process (Join-Path $install 'uninstall.exe') -ArgumentList '--uninstall','--silent' -PassThru -Wait
    if ($uninstall.ExitCode -ne 0) { throw 'Uninstaller dispatch failed' }
    Wait-Until { !(Test-Path $install) } 'uninstall'
    if (!(Test-Path $configPath) -or !(Test-Path $sentinel)) { throw 'Uninstall removed user data' }
    & $cleanupCLI keys show $key --address --home $homeDir --keyring-backend os
    if ($LASTEXITCODE -ne 0) { throw 'Uninstall removed wallet credential' }
    Write-Output 'PASS: install, native GUI start/stop/restart, health, upgrade, uninstall and retained wallet/state'
} finally {
    if ($gui -and !$gui.HasExited) { Stop-Process -Id $gui.Id -Force -ErrorAction SilentlyContinue }
    if (Test-Path $cleanupCLI) { & $cleanupCLI keys delete $key --yes --home $homeDir --keyring-backend os 2>$null }
    $env:LOCALAPPDATA=$originalLocal; $env:APPDATA=$originalRoaming
    Remove-Item $root -Recurse -Force -ErrorAction SilentlyContinue
}
