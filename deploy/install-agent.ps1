# Instala, actualiza o quita el agente de Sentinel como servicio de Windows (SentinelAgent):
# arranca con la PC sin iniciar sesión, corre como LocalSystem y se reinicia solo si se cae.
# Correr en una consola de PowerShell como administrador.
#
#   .\install-agent.ps1 -Server https://sentinel.example.ts.net [-Id pc_main] [-Binary .\sentinel.exe] [-PawnIODir <carpeta>]
#   .\install-agent.ps1 -Update [-Binary .\sentinel.exe]
#   .\install-agent.ps1 -Uninstall
#
# El token del equipo (Settings → Equipos en la UI) se lee de la entrada estándar si viene
# por ahí (Get-Content token.txt | .\install-agent.ps1 ...) o se pide sin mostrarlo. Se
# guarda en %ProgramData%\Sentinel\agent.token, legible solo por SYSTEM y Administradores
# (sin herencia). La misma carpeta tiene el marcador del Event Log y agent.log.
#
# -Id es el id del equipo: tiene que ser el mismo con el que se lo dio de alta en Settings →
# Equipos. Si no se pasa y en el server hay un enchufe "pc_main" sin equipo, se sugiere
# pc_main (así la potencia de ese enchufe aparece en esta PC); si no, el nombre de la PC.
#
# -Update sin -Binary corre `sentinel agent update`: baja la última release de GitHub, la
# verifica (SHA-256) y reinicia el servicio. Con -Binary instala ese binario.
# Desde la versión que trae el auto-update, el agente también se actualiza desde la UI (botón
# Update del host): como corre como LocalSystem, baja la versión pedida, la verifica, renombra
# el .exe en uso a sentinel.exe.old, pone el nuevo y reinicia el servicio. Un agente anterior
# necesita un -Update a mano una vez.
#
# -PawnIODir (opcional) es la carpeta con IntelMSR.bin y LpcIO.bin (de PawnIO.Modules) si el
# driver PawnIO está instalado: temperatura y potencia de la CPU más precisas y el
# ventilador. Sin PawnIO, la temperatura y la potencia salen de los contadores de Windows.
param(
    [string]$Server,
    [string]$Id = '',
    [string]$Binary = '',
    [string]$PawnIODir = '',
    [switch]$Update,
    [switch]$Uninstall
)
$ErrorActionPreference = 'Stop'
$piped = @($input) # el token, si vino por la tubería de PowerShell
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Correr en una consola de PowerShell como administrador.' }

$name = 'SentinelAgent'
$dir = Join-Path $env:ProgramFiles 'Sentinel'
$exe = Join-Path $dir 'sentinel.exe'
$data = Join-Path $env:ProgramData 'Sentinel'
$tokenFile = Join-Path $data 'agent.token'
$svc = Get-Service $name -ErrorAction SilentlyContinue

# Carpeta solo para SYSTEM y Administradores, sin herencia: token, marcador y log.
function Set-PrivateAcl([string]$Path) {
    icacls $Path /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null
    if ($LASTEXITCODE) { throw "icacls $Path falló ($LASTEXITCODE)" }
}

if ($Uninstall) {
    if ($svc) {
        Stop-Service $name -Force -ErrorAction SilentlyContinue
        sc.exe delete $name | Out-Null
    }
    Remove-Item $tokenFile -Force -ErrorAction SilentlyContinue
    Write-Host "Agente quitado. Quedan $dir y $data (marcador del Event Log y agent.log) por si se reinstala."
    return
}

if ($Update) {
    if (-not $svc) { throw "El servicio $name no está instalado: instalarlo con -Server." }
    if ($Binary) {
        if (-not (Test-Path $Binary)) { throw "No está el binario $Binary." }
        & $Binary version | Out-Null
        if ($LASTEXITCODE) { throw "$Binary no corre en esta PC." }
        Stop-Service $name -Force
        Copy-Item $Binary $exe -Force
        Start-Service $name
        Write-Host "Listo: agente actualizado a $(& $exe version)."
    } else {
        & $exe agent update
        if ($LASTEXITCODE) { throw "sentinel agent update falló ($LASTEXITCODE)." }
    }
    return
}

if (-not $Server) { throw 'Falta -Server (por ejemplo https://sentinel.example.ts.net).' }
$Server = $Server.TrimEnd('/')
if (-not $Binary) { $Binary = Join-Path $PSScriptRoot 'sentinel.exe' }
if (-not (Test-Path $Binary)) { throw "No está el binario $Binary (sentinel-windows-amd64.exe de la release, o compilar con GOOS=windows GOARCH=amd64)." }

if (-not $Id) {
    $Id = $env:COMPUTERNAME.ToLower()
    try {
        $plugs = Invoke-RestMethod -Uri "$Server/api/power/plugs" -TimeoutSec 5
        $pc = $plugs | Where-Object { $_.id -eq 'pc_main' -and (-not $_.host_id -or $_.host_id -eq 'pc_main') }
        if ($pc) {
            $Id = 'pc_main'
            Write-Host "El enchufe `"$($pc.name)`" (pc_main) no tiene otro equipo: se usa -Id pc_main."
            Write-Host 'Dalo de alta con ese id en Settings → Equipos y asociá el enchufe a pc_main en Settings → Energía.'
        }
    } catch {
        Write-Host "No se pudo consultar los enchufes del server ($($_.Exception.Message)); se usa -Id $Id."
    }
}

if ($piped.Count -gt 0) {
    $token = [string]$piped[0]
} elseif ([Console]::IsInputRedirected) {
    $token = [Console]::In.ReadLine()
} else {
    $sec = Read-Host -AsSecureString "Token del equipo $Id"
    $bstr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec)
    try { $token = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($bstr) } finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr) }
}
$token = "$token".Trim()
if (-not $token) { throw 'Token vacío.' }

if ($svc) { Stop-Service $name -Force }
New-Item -ItemType Directory -Force $dir, $data | Out-Null
Set-PrivateAcl $data
Copy-Item $Binary $exe -Force
if ($PawnIODir) {
    foreach ($m in 'IntelMSR.bin', 'LpcIO.bin') { Copy-Item (Join-Path $PawnIODir $m) $dir -Force }
}
Set-Content -Path $tokenFile -Value $token -NoNewline -Encoding ascii
icacls $tokenFile /inheritance:r /grant:r '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null
Remove-Variable token

$bin = "`"$exe`" agent --server $Server --id $Id --token-file `"$tokenFile`""
$verbo = if ($svc) { 'config' } else { 'create' } # sin ?: para que ande también en Windows PowerShell 5
sc.exe $verbo $name binPath= $bin start= delayed-auto obj= LocalSystem DisplayName= 'Sentinel agent' | Out-Null
if ($LASTEXITCODE) { throw "sc.exe $verbo falló ($LASTEXITCODE)" }
sc.exe description $name 'Empuja las métricas de esta PC al server de Sentinel' | Out-Null
sc.exe failure $name reset= 86400 actions= restart/10000/restart/60000/restart/300000 | Out-Null
Start-Service $name
Start-Sleep -Seconds 3
$st = (Get-Service $name).Status
Write-Host "Listo: agente $Id empujando a $Server (servicio $st). Log: $data\agent.log"
