#!/bin/sh
# Instala (o quita) el agente de Sentinel en este equipo Linux como servicio de systemd.
# Correr como root, en la carpeta con el binario y deploy/sentinel-agent.service:
#
#   echo "$TOKEN" | sudo sh install-agent.sh --server https://sentinel.example.ts.net --id hub
#   sudo sh install-agent.sh --update [--binary ./sentinel]
#   sudo sh install-agent.sh --uninstall
#
# --update sin --binary corre `sentinel agent update`: baja la última release de GitHub para
# esta arquitectura, la verifica (SHA-256 de SHA256SUMS y que corra) y reinicia el servicio.
# Con --binary instala ese binario y reinicia.
#
# También instala sentinel-agent-update.path y .service (si están al lado de este script):
# el camino para actualizar el agente desde la UI (botón Update del host). El agente no es
# root; deja un pedido en su StateDirectory y esa unit lo atiende como root. Si no están,
# `sentinel agent update` las instala igual.
#
# El token (Settings → Equipos en la UI) se lee de la entrada estándar para que no quede en
# el historial ni en la lista de procesos. Binario: --binary (por defecto ./sentinel); para
# la Raspberry Pi, compilado con GOARCH=arm64.
set -eu

server= id=$(hostname -s | tr '[:upper:]' '[:lower:]') bin= uninstall= update=
unit=$(dirname "$0")/sentinel-agent.service
updpath=$(dirname "$0")/sentinel-agent-update.path
updsvc=$(dirname "$0")/sentinel-agent-update.service
while [ $# -gt 0 ]; do
	case $1 in
	--server) server=$2; shift 2 ;;
	--id) id=$2; shift 2 ;;
	--binary) bin=$2; shift 2 ;;
	--uninstall) uninstall=1; shift ;;
	--update) update=1; shift ;;
	*) echo "opción desconocida: $1" >&2; exit 2 ;;
	esac
done
[ "$(id -u)" = 0 ] || { echo "correr como root (sudo)" >&2; exit 1; }

# install_update_units instala las units del auto-update si están al lado del script.
install_update_units() {
	[ -f "$updpath" ] && [ -f "$updsvc" ] || return 0
	install -m 0644 "$updpath" /etc/systemd/system/sentinel-agent-update.path
	install -m 0644 "$updsvc" /etc/systemd/system/sentinel-agent-update.service
	systemctl daemon-reload
	systemctl enable --now sentinel-agent-update.path
}

if [ -n "$uninstall" ]; then
	systemctl disable --now sentinel-agent sentinel-agent-update.path 2>/dev/null || true
	rm -f /etc/systemd/system/sentinel-agent.service /etc/systemd/system/sentinel-agent-update.path \
		/etc/systemd/system/sentinel-agent-update.service /etc/sentinel/agent.token /etc/sentinel/agent.env
	rmdir /etc/sentinel 2>/dev/null || true
	systemctl daemon-reload
	echo "Agente quitado. El binario queda en /usr/local/bin/sentinel (si lo usa otra cosa)."
	exit 0
fi

if [ -n "$update" ]; then
	[ -f /etc/systemd/system/sentinel-agent.service ] || { echo "el agente no está instalado: instalarlo con --server" >&2; exit 1; }
	install_update_units
	if [ -z "$bin" ]; then
		exec /usr/local/bin/sentinel agent update
	fi
	[ -f "$bin" ] || { echo "no está el binario $bin" >&2; exit 1; }
	"$bin" version >/dev/null || { echo "$bin no corre en este equipo" >&2; exit 1; }
	install -m 0755 "$bin" /usr/local/bin/sentinel.new
	mv /usr/local/bin/sentinel.new /usr/local/bin/sentinel
	systemctl restart sentinel-agent
	echo "Listo: agente actualizado a $(/usr/local/bin/sentinel version)"
	exit 0
fi

bin=${bin:-./sentinel}
[ -n "$server" ] || { echo "falta --server" >&2; exit 2; }
[ -f "$bin" ] || { echo "no está el binario $bin" >&2; exit 1; }
[ -f "$unit" ] || { echo "no está $unit" >&2; exit 1; }
IFS= read -r token || true
[ -n "$token" ] || { echo "falta el token en la entrada estándar" >&2; exit 2; }

install -m 0755 "$bin" /usr/local/bin/sentinel.new
mv /usr/local/bin/sentinel.new /usr/local/bin/sentinel
install -d -m 0755 /etc/sentinel
(umask 077 && printf '%s\n' "$token" > /etc/sentinel/agent.token)
printf 'SENTINEL_SERVER=%s\nSENTINEL_ID=%s\n' "$server" "$id" > /etc/sentinel/agent.env
install -m 0644 "$unit" /etc/systemd/system/sentinel-agent.service
systemctl daemon-reload
systemctl enable sentinel-agent
install_update_units
systemctl restart sentinel-agent
sleep 2
systemctl --no-pager --lines=5 status sentinel-agent || true
echo "Listo: agente $id empujando a $server"
