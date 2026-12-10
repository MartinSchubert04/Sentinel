#!/bin/sh
# Mide CPU y memoria de procesos que ya están corriendo, sin tocarlos.
#
#   sh measure.sh SEGUNDOS nombre=pid [nombre=pid ...]
#
# CPU: tiempo en CPU de todos los hilos (/proc/<pid>/task/*/schedstat, en nanosegundos: con
# utime+stime, en ticks de 10 ms, un agente que casi no hace nada da 0 o 1 tick en 5 minutos)
# al principio y al final, como % de un núcleo.
# Memoria: VmRSS de /proc/<pid>/status cada 10 s (promedio y máximo); al final, RssAnon (la
# parte propia: heap, pilas) y Pss de /proc/<pid>/smaps_rollup (lo que le toca al proceso de
# las páginas compartidas; ojo: varias copias del mismo binario se reparten sus páginas).
set -eu
dur=$1
shift
ticks() { cat /proc/"$1"/task/*/schedstat | awk '{s+=$1} END {printf "%.0f", s/1000}'; } # µs
rss() { awk '/^VmRSS:/{print $2}' "/proc/$1/status"; }

for a in "$@"; do
	n=${a%%=*}
	p=${a#*=}
	eval "t0_$n=$(ticks "$p") sum_$n=0 max_$n=0"
done
s0=$(date +%s)
k=0
while [ $(($(date +%s) - s0)) -lt "$dur" ]; do
	k=$((k + 1))
	for a in "$@"; do
		n=${a%%=*}
		p=${a#*=}
		r=$(rss "$p")
		eval "sum_$n=\$((sum_$n + r)); [ $r -gt \$max_$n ] && max_$n=$r || true"
	done
	sleep 10
done
el=$(($(date +%s) - s0))
printf '%-22s %8s %10s %10s %10s %10s %8s\n' proceso cpu_% rss_prom_kB rss_max_kB anon_kB pss_kB seg
for a in "$@"; do
	n=${a%%=*}
	p=${a#*=}
	eval "t0=\$t0_$n sum=\$sum_$n max=\$max_$n"
	t1=$(ticks "$p")
	pss=$(awk '/^Pss:/{print $2}' "/proc/$p/smaps_rollup")
	anon=$(awk '/^RssAnon:/{print $2}' "/proc/$p/status")
	cpu=$(awk -v d=$((t1 - t0)) -v s="$el" 'BEGIN{printf "%.4f", 100*d/1e6/s}')
	printf '%-22s %8s %10s %10s %10s %10s %8s\n' "$n" "$cpu" $((sum / k)) "$max" "$anon" "$pss" "$el"
done
