package agent

// Units de systemd del auto-update en Linux: las mismas que deploy/sentinel-agent-update.path
// y deploy/sentinel-agent-update.service (TestUnitsMatchDeploy lo comprueba). Las instala
// `sentinel agent update` como root si faltan o cambiaron (units_linux.go).

const (
	updatePathUnit    = "sentinel-agent-update.path"
	updateServiceUnit = "sentinel-agent-update.service"
)

var updateUnits = map[string]string{
	updatePathUnit: `# Auto-update del agente de Sentinel en Linux, parte 1 de 2.
#
# El agente corre sin root (DynamicUser) y no puede reemplazar su binario ni reiniciarse.
# Cuando el server le pide una versión (botón Update de la UI), deja la versión en
# update-request de su StateDirectory. Esta unit vigila ese archivo y arranca
# sentinel-agent-update.service, que hace la actualización como root.
#
# Con DynamicUser el StateDirectory real es /var/lib/private/sentinel-agent
# (/var/lib/sentinel-agent es un link). Los instalan install-agent.sh y "sentinel agent update".
[Unit]
Description=Sentinel agent: pedido de actualización desde la UI

[Path]
PathExists=/var/lib/private/sentinel-agent/update-request
Unit=sentinel-agent-update.service

[Install]
WantedBy=paths.target
`,
	updateServiceUnit: `# Auto-update del agente de Sentinel en Linux, parte 2 de 2 (la dispara
# sentinel-agent-update.path).
#
# Corre como root "sentinel agent update --request": lee y borra el archivo de pedido (sin
# seguir links, solo una versión X.Y.Z; cualquier otra cosa se descarta), baja
# sentinel-linux-<arch> de la release de GitHub de esa versión, lo verifica contra el
# SHA256SUMS de la misma release, nunca baja de versión, reemplaza /usr/local/bin/sentinel y
# reinicia sentinel-agent. Deja el resultado en update-result para que el agente informe el
# error si lo hubo.
[Unit]
Description=Sentinel agent: actualizar a la versión pedida desde la UI
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/sentinel agent update --request /var/lib/private/sentinel-agent/update-request
TimeoutStartSec=10min

NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=/usr/local/bin /etc/systemd/system /var/lib/private/sentinel-agent
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
RestrictNamespaces=yes
LockPersonality=yes
`,
}
