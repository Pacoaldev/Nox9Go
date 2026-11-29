# Root from the script's own location, like start-nox9go.ps1: a hard-coded
# checkout path only works on the machine that wrote it.
$ProjectRoot = Split-Path $PSScriptRoot -Parent
Set-Location -Path $ProjectRoot

function Stop-NoxProcesses {
    Write-Host "Deteniendo procesos nox9go y nox9go-tray..." -ForegroundColor Yellow
    Stop-Process -Name "nox9go", "nox9go-tray" -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 1
}

function Build-Web {
    Write-Host "Compilando frontend (bun run build)..." -ForegroundColor Cyan
    Push-Location -Path ".\web"
    try {
        bun run build
        if ($LASTEXITCODE -ne 0) {
            throw "Falló 'bun run build' con código $LASTEXITCODE."
        }
    }
    finally {
        Pop-Location
    }
}

function Build-GoBinaries {
    if (-not (Test-Path -Path ".\VERSION")) {
        throw "No se encontró el archivo VERSION en $ProjectRoot"
    }

    $v = (Get-Content -Raw -Path ".\VERSION").Trim()
    Write-Host "Compilando binarios Go (versión: $v)..." -ForegroundColor Cyan

    go build -ldflags "-X `"nox9go/proxy/internal/updater.CurrentVersion=$v`"" -o nox9go.exe ./cmd/nox9go/
    if ($LASTEXITCODE -ne 0) {
        throw "Falló la compilación de nox9go.exe"
    }

    go build -ldflags "-H=windowsgui" -o nox9go-tray.exe ./cmd/nox9go-tray/
    if ($LASTEXITCODE -ne 0) {
        throw "Falló la compilación de nox9go-tray.exe"
    }

    Write-Host "BUILD_OK" -ForegroundColor Green
}

function Start-NoxScript {
    Set-Location -Path $ProjectRoot
    $startScript = Join-Path $ProjectRoot "scripts\start-nox9go.ps1"

    if (-not (Test-Path -Path $startScript)) {
        throw "No se encontró el script de inicio en: $startScript"
    }

    Write-Host "Ejecutando $startScript..." -ForegroundColor Green
    & $startScript

    Start-Sleep -Seconds 2
    $running = Get-Process -Name "nox9go", "nox9go-tray" -ErrorAction SilentlyContinue
    if ($running) {
        Write-Host "Procesos activos: $($running.Name -join ', ')" -ForegroundColor Green
    }
    else {
        Write-Host "Aviso: start-nox9go.ps1 terminó, pero no se detectan procesos activos." -ForegroundColor Yellow
    }
}

function Show-Menu {
    Clear-Host
    Write-Host "==========================================" -ForegroundColor Magenta
    Write-Host "           NOX9GO - BUILD & RUN           " -ForegroundColor Magenta
    Write-Host "==========================================" -ForegroundColor Magenta
    Write-Host "[1] Todo (Detener + Web + Go + Iniciar)"
    Write-Host "[2] Compilar todo (Detener + Web + Go)"
    Write-Host "[3] Solo Go + Iniciar"
    Write-Host "[4] Solo Web"
    Write-Host "[5] Detener e Iniciar (sin compilar)"
    Write-Host "[0] Salir"
    Write-Host "------------------------------------------"
}

$salir = $false

do {
    Show-Menu
    $opcion = Read-Host "Selecciona una opción"

    try {
        switch ($opcion) {
            "1" {
                Stop-NoxProcesses
                Build-Web
                Build-GoBinaries
                Start-NoxScript
                $salir = $true
            }
            "2" {
                Stop-NoxProcesses
                Build-Web
                Build-GoBinaries
                Pause
            }
            "3" {
                Stop-NoxProcesses
                Build-GoBinaries
                Start-NoxScript
                $salir = $true
            }
            "4" {
                Build-Web
                Pause
            }
            "5" {
                Stop-NoxProcesses
                Start-NoxScript
                $salir = $true
            }
            "0" {
                Write-Host "Saliendo..." -ForegroundColor Gray
                $salir = $true
            }
            default {
                Write-Host "Opción no válida." -ForegroundColor Red
                Start-Sleep -Seconds 1
            }
        }
    }
    catch {
        Write-Host "Error: $($_.Exception.Message)" -ForegroundColor Red
        Pause
    }
} while (-not $salir)