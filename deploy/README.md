# Deploy

El server no tiene Go ni Node: todo se compila con Docker.

```sh
sudo sh deploy/install.sh     # compila, instala /usr/local/bin/sentinel y habilita sentinel.service
```

- **Compilar solo los binarios** (linux/amd64 y linux/arm64, sin cgo):
  `docker build -f deploy/Dockerfile --build-arg VERSION=v0.1.0 --output type=local,dest=bin .`
- **Datos:** `/mnt/data/sentinel` (`sentinel.db` y `secrets.json`). Todo lo demás se configura
  desde la UI.
- **Dónde escucha:** `/etc/default/sentinel`, por ejemplo
  `SENTINEL_LISTEN=127.0.0.1:8787,172.17.0.1:8787` (la segunda es la IP de `docker0`, para que
  Home Assistant llegue como `host.docker.internal`; agregá ese nombre en Settings → General →
  Nombres permitidos). Para entrar desde el tailnet: `tailscale serve --bg 8787`.
- **Agentes** (hub, PCs): dar de alta el equipo en Settings → Equipos (muestra el token una sola
  vez) y correr `sentinel agent` en ese equipo como servicio (abajo).
- **Placas** (ESP32 con [Sentinel-ESP](https://github.com/MartinSchubert04/Sentinel-ESP)): en
  Settings → Hosts cargar la dirección para las placas (la IP del server en la LAN y un puerto
  libre, por ejemplo `192.0.2.10:8790`) y agregar la placa: muestra su `sentinel_config.h`.
  Compilar desde GitHub usa la imagen `sentinel-builder`, que arma `install.sh`.
- **Release:** el `docker build` de arriba deja también `sentinel-windows-amd64.exe` y
  `SHA256SUMS`. Esos cuatro archivos son los assets de una release de GitHub: de ahí baja
  `sentinel agent update`.

## Agente en Linux (hub)

```sh
echo "$TOKEN" | sudo sh deploy/install-agent.sh --server https://sentinel.example.ts.net --id hub --binary bin/sentinel-linux-arm64
sudo sh deploy/install-agent.sh --update                 # última release de GitHub
sudo sh deploy/install-agent.sh --update --binary ./sentinel   # o un binario propio
sudo sh deploy/install-agent.sh --uninstall
```

Instala también `sentinel-agent-update.path` y `.service`: el camino para actualizar el agente
desde la UI (botón Update del host). El agente no es root: deja la versión pedida en su
StateDirectory y esa unit la instala como root (detalle en `docs/PLAN.md`, "Auto-update del
agente"). Un agente instalado antes necesita, una vez,
`sudo sentinel agent update && sudo sentinel agent update` (la primera baja la versión nueva y
la segunda instala las units).

## Agente en Windows (PC main)

1. En Settings → Equipos, dar de alta el equipo con id `pc_main` (si en Settings → Energía
   hay un enchufe "PC main", la pantalla de alta sugiere su id) y copiar el token.
2. En Settings → Energía, editar el enchufe "PC main" y elegir `pc_main` en "Equipo que
   alimenta" (se puede antes de que el equipo mande datos).
3. En la PC, en una consola de PowerShell **como administrador**, en la carpeta con
   `install-agent.ps1` y `sentinel.exe` (`sentinel-windows-amd64.exe` renombrado):

```powershell
.\install-agent.ps1 -Server https://sentinel.example.ts.net          # pide el token sin mostrarlo
Get-Content token.txt | .\install-agent.ps1 -Server https://sentinel.example.ts.net -Id pc_main
.\install-agent.ps1 -Update                    # última release de GitHub (sentinel agent update)
.\install-agent.ps1 -Update -Binary .\sentinel.exe
.\install-agent.ps1 -Uninstall
```

- Sin `-Id`, si el server tiene un enchufe `pc_main` sin otro equipo, usa `pc_main`; si no, el
  nombre de la PC. Tiene que ser el mismo id que en Settings → Equipos.
- Queda el servicio `SentinelAgent` (LocalSystem, inicio automático retrasado, se reinicia si
  se cae), el binario en `%ProgramFiles%\Sentinel` y en `%ProgramData%\Sentinel` (solo SYSTEM
  y Administradores) el token, el marcador del Event Log y `agent.log`.
- Para mirar: `Get-Service SentinelAgent`, `Get-Content $env:ProgramData\Sentinel\agent.log`.
- Update desde la UI: el servicio (LocalSystem) baja la versión pedida, la verifica, deja el
  `.exe` viejo como `sentinel.exe.old` y se reinicia. Un agente instalado antes necesita una
  vez `.\install-agent.ps1 -Update` (o `sentinel.exe agent update` como administrador).
- Sin instalar nada, para probar: `$env:SENTINEL_TOKEN='...'; .\sentinel.exe agent --server
  https://sentinel.example.ts.net --id pc_main` (Ctrl+C para cortar). No hace falta ser
  administrador: todo se mide igual salvo PawnIO.
- Temperatura y potencia de la CPU: salen de los contadores de Windows (zonas térmicas de
  ACPI y RAPL), sin drivers. Si la placa no expone zonas térmicas, la temperatura no aparece
  (la UI no muestra el gráfico ni el valor). Con el driver PawnIO instalado, `-PawnIODir` con
  `IntelMSR.bin` y `LpcIO.bin` da la temperatura del paquete y el ventilador.
- GPU NVIDIA: por `nvml.dll`, que instala el driver; sin GPU NVIDIA no aparece.

## Desde consumo-pc

Sentinel usa el mismo puerto y el mismo `/api/live`, así que reemplaza a consumo-pc:

```sh
sudo systemctl stop consumo-pc
sudo sentinel import-consumo --dir /ruta/a/consumo-pc --data /mnt/data/sentinel
sudo systemctl restart sentinel
sudo systemctl disable consumo-pc
```

`import-consumo` trae los enchufes (las `local_key` van a `secrets.json`), el intervalo, la
retención, los nombres permitidos y todo el histórico (`minute`/`hour` → enchufe `server`,
`minute_<id>`/`hour_<id>` → enchufe `<id>`). Se puede correr más de una vez: no duplica nada.
