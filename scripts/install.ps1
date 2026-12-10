# Instala agentbus en Windows y lo configura en todos los clientes de IA.
#
#   gh release download --repo flitsas/agentbus --pattern install.ps1 --dir $env:TEMP --clobber
#   powershell -ExecutionPolicy Bypass -File "$env:TEMP\install.ps1"
#
# El repositorio es privado: hace falta el GitHub CLI (gh) con sesión iniciada
# en una cuenta con acceso a la organización (`gh auth login`).
# Variables opcionales: AGENTBUS_REPO (por defecto flitsas/agentbus),
#   AGENTBUS_BIN_DIR, AGENTBUS_LIBRARY, AGENTBUS_DOWNLOAD_URL.
#
# Consejo: activa el "Modo de desarrollador" de Windows para que la biblioteca
# use enlaces simbólicos (si no, usa junctions y copias, que también funcionan).
$ErrorActionPreference = 'Stop'

$Repo = if ($env:AGENTBUS_REPO) { $env:AGENTBUS_REPO } else { 'flitsas/agentbus' }
$BinDir = if ($env:AGENTBUS_BIN_DIR) { $env:AGENTBUS_BIN_DIR } else { Join-Path $env:LOCALAPPDATA 'agentbus\bin' }

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$asset = "agentbus_windows_$arch.exe"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("agentbus-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null

try {
    Write-Host "Descargando $asset de $Repo..."
    $gh = Get-Command gh -ErrorAction SilentlyContinue
    if ($env:AGENTBUS_DOWNLOAD_URL) {
        Invoke-WebRequest "$env:AGENTBUS_DOWNLOAD_URL/$asset" -OutFile (Join-Path $tmp $asset) -UseBasicParsing
        Invoke-WebRequest "$env:AGENTBUS_DOWNLOAD_URL/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt') -UseBasicParsing
    } elseif ($gh) {
        & $gh.Source release download --repo $Repo --pattern $asset --pattern checksums.txt --dir $tmp
        if ($LASTEXITCODE -ne 0) { throw "No se pudo descargar de $Repo. ¿Ejecutaste 'gh auth login' con una cuenta de la organización?" }
    } else {
        throw "Falta el GitHub CLI: instálalo con 'winget install GitHub.cli', ejecuta 'gh auth login' y vuelve a intentarlo."
    }

    $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $asset }
    $expected = ($line -split '\s+')[0]
    $actual = (Get-FileHash (Join-Path $tmp $asset) -Algorithm SHA256).Hash.ToLower()
    if (-not $expected -or $expected -ne $actual) { throw "La suma SHA-256 no coincide: descarga corrupta o manipulada." }

    New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
    $exe = Join-Path $BinDir 'agentbus.exe'
    if (Test-Path $exe) {
        # Un .exe en uso no se puede sobrescribir, pero sí renombrar.
        Remove-Item "$exe.old" -Force -ErrorAction SilentlyContinue
        Rename-Item $exe "agentbus.exe.old"
    }
    Copy-Item (Join-Path $tmp $asset) $exe
    Write-Host "Instalado en $exe"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($userPath -split ';') -notcontains $BinDir) {
        [Environment]::SetEnvironmentVariable('Path', "$userPath;$BinDir", 'User')
        $env:Path = "$env:Path;$BinDir"
        Write-Host "Añadido $BinDir al PATH del usuario."
    }

    if ($env:AGENTBUS_LIBRARY) { & $exe install --library $env:AGENTBUS_LIBRARY } else { & $exe install }
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
