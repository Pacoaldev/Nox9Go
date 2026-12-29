# Launch NOX9GO: gateway (if needed) + tray icon + dashboard in the browser.
# No console flash: gateway CLI is CUI; invoke it with CreateNoWindow.
$ErrorActionPreference = 'Stop'
$Root = Split-Path $PSScriptRoot -Parent
$Gateway = Join-Path $Root 'nox9go.exe'
$Tray = Join-Path $Root 'nox9go-tray.exe'

if (-not (Test-Path $Gateway)) { throw "Missing $Gateway - build it first (go build -o nox9go.exe ./cmd/nox9go/)" }
if (-not (Test-Path $Tray)) {
    throw "Missing $Tray - build with: go build -ldflags=`"-H=windowsgui`" -o nox9go-tray.exe ./cmd/nox9go-tray/"
}

# Run the CLI without a console window and capture its output.
function Invoke-GatewayHidden {
    param([Parameter(Mandatory)][string[]]$ArgumentList)
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $Gateway
    $psi.Arguments = ($ArgumentList -join ' ')
    $psi.WorkingDirectory = $Root
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $p = [System.Diagnostics.Process]::Start($psi)
    $stdout = $p.StandardOutput.ReadToEnd()
    $stderr = $p.StandardError.ReadToEnd()
    $p.WaitForExit()
    [pscustomobject]@{
        ExitCode = $p.ExitCode
        Output   = ($stdout + $stderr)
    }
}

# Decide on the structured status, not on human prose, and take the address from
# the CLI so PORT, .env or a profile flag are honoured. This used to poll a
# hard-coded 20130 and match the text "is running".
function Get-GatewayStatus {
    $raw = (Invoke-GatewayHidden -ArgumentList @('status', '--json')).Output
    try {
        return $raw | ConvertFrom-Json
    } catch {
        throw "Could not read the gateway status as JSON. Output was: $raw"
    }
}

$status = Get-GatewayStatus
if (-not $status.running) {
    [void](Invoke-GatewayHidden -ArgumentList @('start'))
    $deadline = (Get-Date).AddSeconds(20)
    do {
        Start-Sleep -Milliseconds 300
        try {
            $r = Invoke-WebRequest -Uri $status.dashboard -UseBasicParsing -TimeoutSec 2
            if ($r.StatusCode -ge 200) { break }
        } catch { }
    } while ((Get-Date) -lt $deadline)
    $status = Get-GatewayStatus
}

# Replace any existing tray (old console build must not stay alive). A tray left
# running with higher privileges cannot be stopped from here, and because this
# script stops on errors that abort used to end the launcher before the
# dashboard opened. Report it and carry on.
try {
    Get-Process -Name 'nox9go-tray' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction Stop
} catch {
    Write-Host "Warning: an existing nox9go-tray could not be stopped ($($_.Exception.Message)). Close it manually if you see two tray icons."
}
Start-Sleep -Milliseconds 400
Start-Process -FilePath $Tray -WorkingDirectory $Root -WindowStyle Hidden

# Open the dashboard on the address the gateway actually answers on.
Start-Process $status.dashboard

# PhoneBox bridge: pushes gateway readings onto a desk panel, when one is set up.
# It is optional on three counts — no PhoneBox agent here, no credential paired,
# or the bridge already running — and each of those is reported, never guessed: an
# operator who sees no widgets on the phone should be able to tell which of the
# three it is from this output.
$Bridge = Join-Path $Root 'scripts\phonebox-push.mjs'
$PhoneBoxAgent = 'http://127.0.0.1:8765/api/push'

function Get-BridgeProcess {
    # Match the command line, not the image name: bun can be shifted by a
    # launcher, and a second copy of the bridge means every reading is pushed
    # twice and every alert notified twice.
    return Get-CimInstance Win32_Process -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -like '*phonebox-push.mjs*' -and $_.Name -ne 'bash.exe' -and $_.Name -ne 'powershell.exe' }
}

function Get-DeviceToken {
    $fromEnv = @(
        $env:NOX9GO_DEVICE_TOKEN,
        [Environment]::GetEnvironmentVariable('NOX9GO_DEVICE_TOKEN', 'User'),
        [Environment]::GetEnvironmentVariable('NOX9GO_DEVICE_TOKEN', 'Machine')
    ) | Where-Object { $_ }
    return $fromEnv | Select-Object -First 1
}

if (Test-Path $Bridge) {
    if (-not (Get-Command bun -ErrorAction SilentlyContinue)) {
        Write-Host 'PhoneBox bridge skipped: bun is not on the PATH.'
    } elseif (Get-BridgeProcess) {
        Write-Host 'PhoneBox bridge already running.'
    } else {
        $deviceToken = Get-DeviceToken
        $cliToken = $env:NOX9GO_CLI_TOKEN
        $agentUp = $false
        try {
            [void](Invoke-WebRequest -Uri $PhoneBoxAgent -UseBasicParsing -TimeoutSec 2)
            $agentUp = $true
        } catch { }
        if (-not ($deviceToken -or $cliToken)) {
            Write-Host 'PhoneBox bridge skipped: pair a device in the dashboard panel (NOX9GO_DEVICE_TOKEN) or set NOX9GO_CLI_TOKEN.'
        } elseif (-not $agentUp) {
            Write-Host 'PhoneBox bridge skipped: the PhoneBox agent does not answer on 127.0.0.1:8765.'
        } else {
            $bridgeLog = Join-Path $env:LOCALAPPDATA 'nox9go-phonebox.log'
            if ($deviceToken) { $env:NOX9GO_DEVICE_TOKEN = $deviceToken }
            Start-Process -FilePath (Get-Command bun).Source -ArgumentList @('scripts/phonebox-push.mjs') `
                -WorkingDirectory $Root -WindowStyle Hidden `
                -RedirectStandardOutput $bridgeLog -RedirectStandardError "$bridgeLog.err"
            Write-Host "PhoneBox bridge started (log: $bridgeLog)"
        }
    }
}
