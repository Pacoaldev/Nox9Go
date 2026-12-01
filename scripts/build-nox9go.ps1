param(
    # Acción del menú a ejecutar sin preguntar, para que un script o un agente
    # pueda manejar el mismo rebuild que hacés a mano. Sin este parámetro el
    # menú pregunta como siempre:
    #   .\scripts\build-nox9go.ps1 -Action 1
    [ValidateSet('1', '2', '3', '4', '5')]
    [string]$Action
)

# Root from the script's own location, like start-nox9go.ps1: a hard-coded
# checkout path only works on the machine that wrote it.
$ProjectRoot = Split-Path $PSScriptRoot -Parent
Set-Location -Path $ProjectRoot

function Stop-NoxProcesses {
    Write-Host "Deteniendo procesos nox9go y nox9go-tray..." -ForegroundColor Yellow
    Stop-Process -Name "nox9go", "nox9go-tray" -Force -ErrorAction SilentlyContinue
    # Un sleep fijo compite contra el sistema: el build de Go escribe nox9go.exe,
    # y un proceso que todavía no soltó el archivo lo hace fallar con
    # "Access is denied". Se espera la salida real y recién entonces se sigue.
    Wait-Process -Name "nox9go", "nox9go-tray" -Timeout 10 -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 300
}

function Invoke-WebChecks {
    # El ratchet de Svelte es el único gate que ve un identificador sin resolver
    # (un ReferenceError esperando el click del usuario): ni 'vite build' ni
    # oxlint lo detectan. Corre antes del build para no producir un dist roto.
    Write-Host "Verificando Svelte (ratchet)..." -ForegroundColor Cyan
    bun run ratchet:svelte
    if ($LASTEXITCODE -ne 0) {
        throw "Falló 'bun run ratchet:svelte' con código $LASTEXITCODE. Corregí el error, o corré 'bun run ratchet:svelte -- --update' si la deuda bajó de verdad."
    }
}

function Build-Web {
    Write-Host "Compilando frontend (bun run build)..." -ForegroundColor Cyan
    Push-Location -Path ".\web"
    try {
        Invoke-WebChecks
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

    # 'go vet' necesita web/dist: 'web/embed.go' es un //go:embed all:dist, así
    # que sin dist falla por el embed y no por el análisis. Se omite con aviso
    # en vez de inventar un stub.
    if (Test-Path -Path ".\web\dist\index.html") {
        Write-Host "Analizando (go vet)..." -ForegroundColor Cyan
        go vet ./...
        if ($LASTEXITCODE -ne 0) {
            throw "Falló 'go vet ./...'"
        }
    }
    else {
        Write-Host "Aviso: sin web\dist se omite 'go vet ./...' (el embed no compila sin dist)." -ForegroundColor Yellow
    }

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
    Write-Host "[4] Solo Web (aviso: no se ve hasta reconstruir el binario)"
    Write-Host "[5] Detener e Iniciar (sin compilar)"
    Write-Host "[0] Salir"
    Write-Host "------------------------------------------"
}

$salir = $false

do {
    if (-not $Action) {
        Show-Menu
    }
    if ($Action) {
        # Sin menú: la misma acción, elegida desde la línea de comandos.
        $opcion = $Action
        Write-Host "Opción preseleccionada: [$Action]" -ForegroundColor Cyan
    }
    else {
        $opcion = Read-Host "Selecciona una opción"
    }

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
                Write-Host "Recordá: el binario sigue embebiendo el dist anterior, así que el dashboard en vivo NO cambió. Usá [3] para reconstruirlo con este dist y aplicarlo." -ForegroundColor Yellow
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