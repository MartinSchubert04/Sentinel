# Instala (o quita) el agente de Sentinel como servicio de Windows: arranca con la PC, sin
# iniciar sesión, y se reinicia solo si se cae.
#
#   .\install-agent.ps1 -Server https://sentinel.example.ts.net [-Id main] [-Binary .\sentinel.exe] [-PawnIODir <carpeta>]
#   .\install-agent.ps1 -Uninstall
#
# Pide el token (Settings → Equipos en la UI) sin mostrarlo y lo guarda en
# %ProgramData%\Sentinel\agent.token, legible solo por SYSTEM y Administradores.
# Corre como LocalSystem: el driver PawnIO (temperatura, potencia y ventilador de la CPU)
# solo admite administradores. -PawnIODir es la carpeta con IntelMSR.bin y LpcIO.bin
# (de PawnIO.Modules); se copian junto al binario.
param(
    [string]$Server,
    [string]$Id = $env:COMPUTERNAME.ToLower(),
    [string]$Binary = (Join-Path $PSScriptRoot 'sentinel.exe'),
    [string]$PawnIODir = '',
    [switch]$Uninstall
)
$ErrorActionPreference = 'Stop'
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Correr en una consola de PowerShell como administrador.' }

$name = 'SentinelAgent'
$dir = Join-Path $env:ProgramFiles 'Sentinel'
$data = Join-Path $env:ProgramData 'Sentinel'
$tokenFile = Join-Path $data 'agent.token'
$existe = [bool](Get-Service $name -ErrorAction SilentlyContinue)
if ($existe) { Stop-Service $name -Force }

if ($Uninstall) {
    if ($existe) { sc.exe delete $name | Out-Null }
    Remove-Item $tokenFile -Force -ErrorAction SilentlyContinue
    Write-Host "Agente quitado. Quedan $dir y $data por si se reinstala."
    return
}
if (-not $Server) { throw 'Falta -Server (por ejemplo https://sentinel.example.ts.net).' }
if (-not (Test-Path $Binary)) { throw "No está el binario $Binary (compilar con GOOS=windows GOARCH=amd64)." }

New-Item -ItemType Directory -Force $dir, $data | Out-Null
Copy-Item $Binary (Join-Path $dir 'sentinel.exe') -Force
if ($PawnIODir) {
    foreach ($m in 'IntelMSR.bin', 'LpcIO.bin') { Copy-Item (Join-Path $PawnIODir $m) $dir -Force }
}

$sec = Read-Host -AsSecureString 'Token del equipo'
$token = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec))
if (-not $token) { throw 'Token vacío.' }
Set-Content -Path $tokenFile -Value $token -NoNewline -Encoding ascii
# Solo SYSTEM y Administradores, sin herencia.
icacls $tokenFile /inheritance:r /grant:r '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null

$exe = Join-Path $dir 'sentinel.exe'
$bin = "`"$exe`" agent --server $Server --id $Id --token-file `"$tokenFile`""
$verbo = if ($existe) { 'config' } else { 'create' } # sin ?: para que ande también en Windows PowerShell 5
sc.exe $verbo $name binPath= $bin start= delayed-auto obj= LocalSystem DisplayName= 'Sentinel agent' | Out-Null
if ($LASTEXITCODE) { throw "sc.exe falló ($LASTEXITCODE)" }
sc.exe description $name 'Empuja las métricas de esta PC al server de Sentinel' | Out-Null
sc.exe failure $name reset= 86400 actions= restart/10000/restart/60000/restart/300000 | Out-Null
Start-Service $name
Write-Host "Listo: agente $Id empujando a $Server"
