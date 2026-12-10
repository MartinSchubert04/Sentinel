# Mide CPU y memoria de procesos de Windows que ya están corriendo, sin tocarlos (lo mismo que
# measure.sh en Linux).
#
#   .\measure.ps1 -Seconds 300 -Procs resumen=1234,detalle=5678
#
# CPU: QueryProcessCycleTime (ciclos de todos los hilos, contados por el procesador) al
# principio y al final, pasado a tiempo con la frecuencia nominal (~MHz del registro), como %
# de un núcleo. GetProcessTimes (TotalProcessorTime) va al lado como referencia: Windows lo
# cuenta por muestreo y un proceso que casi no hace nada puede dar 0.
# Memoria: working set (lo que Windows llama memoria en uso del proceso, el equivalente del
# RSS) cada 10 s, promedio y máximo; al final, el working set privado (lo propio: heap, pilas,
# sin las páginas del binario y las DLL, que se comparten) y los bytes privados (commit).
param(
    [int]$Seconds = 300,
    [Parameter(Mandatory)] [string[]]$Procs
)
$ErrorActionPreference = 'Stop'
Add-Type -Namespace Sentinel -Name Win -MemberDefinition @'
[DllImport("kernel32.dll")] public static extern bool QueryProcessCycleTime(IntPtr h, out ulong cycles);
'@
$mhz = Get-ItemPropertyValue 'HKLM:\HARDWARE\DESCRIPTION\System\CentralProcessor\0' -Name '~MHz'

$list = foreach ($p in $Procs) {
    $name, $id = $p -split '='
    $proc = Get-Process -Id ([int]$id)
    $cyc = [uint64]0
    [void][Sentinel.Win]::QueryProcessCycleTime($proc.Handle, [ref]$cyc)
    [pscustomobject]@{ Name = $name; Proc = $proc; Cyc0 = $cyc; Cpu0 = $proc.TotalProcessorTime; WS = [Collections.Generic.List[double]]::new() }
}
$t0 = Get-Date
while (((Get-Date) - $t0).TotalSeconds -lt $Seconds) {
    foreach ($x in $list) { $x.Proc.Refresh(); $x.WS.Add($x.Proc.WorkingSet64) }
    Start-Sleep -Seconds 10
}
$elapsed = ((Get-Date) - $t0).TotalSeconds
foreach ($x in $list) {
    $x.Proc.Refresh()
    $cyc = [uint64]0
    [void][Sentinel.Win]::QueryProcessCycleTime($x.Proc.Handle, [ref]$cyc)
    $cpuCyc = ($cyc - $x.Cyc0) / ($mhz * 1e6) / $elapsed * 100
    $cpuTicks = ($x.Proc.TotalProcessorTime - $x.Cpu0).TotalSeconds / $elapsed * 100
    $priv = (Get-CimInstance Win32_PerfFormattedData_PerfProc_Process -Filter "IDProcess=$($x.Proc.Id)").WorkingSetPrivate
    [pscustomobject]@{
        Proceso      = $x.Name
        'CPU % (ciclos)' = [math]::Round($cpuCyc, 4)
        'CPU % (tiempos)' = [math]::Round($cpuTicks, 4)
        'WS prom. MB' = [math]::Round(($x.WS | Measure-Object -Average).Average / 1MB, 1)
        'WS máx. MB'  = [math]::Round(($x.WS | Measure-Object -Maximum).Maximum / 1MB, 1)
        'WS privado MB' = [math]::Round($priv / 1MB, 1)
        'Commit MB'   = [math]::Round($x.Proc.PrivateMemorySize64 / 1MB, 1)
        Hilos        = $x.Proc.Threads.Count
    }
}
