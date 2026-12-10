#!/bin/sh
# Mide CPU y memoria de procesos que ya están corriendo, sin tocarlos.
#
#   sh measure.sh SEGUNDOS nombre=pid [nombre=pid ...]
#
# CPU: utime+stime de /proc/<pid>/stat al principio y al final (% de un núcleo).
# Memoria: VmRSS de /proc/<pid>/status cada 10 s (promedio y máximo) y Pss de
# /proc/<pid>/smaps_rollup al final (lo que le toca al proceso de las páginas compartidas).
set -eu
dur=$1
shift
tck=$(getconf CLK_TCK)
ticks() { awk '{print $14+$15}' "/proc/$1/stat"; }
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
printf '%-22s %8s %10s %10s %10s %8s\n' proceso cpu_% rss_prom_kB rss_max_kB pss_kB seg
for a in "$@"; do
	n=${a%%=*}
	p=${a#*=}
	eval "t0=\$t0_$n sum=\$sum_$n max=\$max_$n"
	t1=$(ticks "$p")
	pss=$(awk '/^Pss:/{print $2}' "/proc/$p/smaps_rollup")
	cpu=$(awk -v d=$((t1 - t0)) -v s="$el" -v h="$tck" 'BEGIN{printf "%.3f", 100*d/h/s}')
	printf '%-22s %8s %10s %10s %10s %8s\n' "$n" "$cpu" $((sum / k)) "$max" "$pss" "$el"
done
