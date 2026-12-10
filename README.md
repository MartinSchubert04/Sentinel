<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/brand/logo-light.svg">
  <img alt="Sentinel" src="docs/brand/logo-dark.svg" height="88">
</picture>

### Monitor de la infraestructura de tu casa

Energía y factura de luz, equipos, apps, Home Assistant, red y logs en un solo binario.<br>
Sin cluster, sin base externa, sin nube.

[![CI](https://img.shields.io/github/actions/workflow/status/MartinSchubert04/Sentinel/ci.yml?branch=main&style=flat-square&label=CI&logo=githubactions&logoColor=white)](https://github.com/MartinSchubert04/Sentinel/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/MartinSchubert04/Sentinel?style=flat-square&color=6ee7b7&label=release)](https://github.com/MartinSchubert04/Sentinel/releases/latest)
[![Último commit](https://img.shields.io/github/last-commit/MartinSchubert04/Sentinel?style=flat-square&color=2a2d33&label=%C3%BAltimo%20commit)](https://github.com/MartinSchubert04/Sentinel/commits/main)
<br>
![Go](https://img.shields.io/github/go-mod/go-version/MartinSchubert04/Sentinel?style=flat-square&logo=go&logoColor=white&color=00ADD8&label=Go)
![Svelte 5](https://img.shields.io/badge/Svelte-5-FF3E00?style=flat-square&logo=svelte&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-embebido-003B57?style=flat-square&logo=sqlite&logoColor=white)
![Linux](https://img.shields.io/badge/Linux-amd64%20%C2%B7%20arm64-FCC624?style=flat-square&logo=linux&logoColor=black)
![Windows](https://img.shields.io/badge/Windows-agente-0078D6?style=flat-square&logo=windows&logoColor=white)
![Tailscale](https://img.shields.io/badge/Tailscale-listo-242424?style=flat-square&logo=tailscale&logoColor=white)
![Home Assistant](https://img.shields.io/badge/Home%20Assistant-integrado-18BCF2?style=flat-square&logo=homeassistant&logoColor=white)

[Funciones](#funciones) · [Instalación](#instalación) · [Configuración](#configuración) · [Arquitectura](docs/PLAN.md) · [Diseño](DESIGN.md)

<br>

<img alt="Sentinel: vista Resumen" src="docs/brand/screenshot.png" width="900">

<sub>La captura usa datos inventados.</sub>

</div>

## Funciones

<table>
<tr>
<td width="50%" valign="top">

**⚡ Energía y factura de luz**<br>
Consumo en vivo por enchufe (Tuya local, sin nube), histórico por hora, día y mes, y costo de cada equipo. Subís el PDF de la factura y saca solo los precios con y sin subsidio, el tope subsidiado, los impuestos y **cuánto cuesta cada kWh que sumás hoy**. Proyecta la próxima factura y avisa cuándo vas a pasar el tope.

</td>
<td width="50%" valign="top">

**🖥️ Equipos**<br>
CPU por núcleo, RAM desglosada (sistema, programas, contenedores, caché), GPU, temperaturas, ventiladores, discos, red, procesos y contenedores. El server se mide a sí mismo; el resto de los equipos manda sus datos con un agente que en una Raspberry Pi casi no se nota.

</td>
</tr>
<tr>
<td valign="top">

**🧩 Apps**<br>
Todas las apps vivas del server, en contenedores o no, con su logo, una descripción de una línea y el link por Tailscale para abrirlas de una. Agrupa los proyectos de Compose y marca las caídas o reiniciando.

</td>
<td valign="top">

**🏠 Hogar** <sub>en camino</sub><br>
Home Assistant por WebSocket: estados en vivo por área, clima, luces, presencia y dispositivos.

</td>
</tr>
<tr>
<td valign="top">

**🌐 Red** <sub>en camino</sub><br>
Mapa de la red con el tipo de cada equipo, quién está conectado, qué dominios consulta cada uno (AdGuard) y las conexiones del server en vivo.

</td>
<td valign="top">

**📜 Logs** <sub>en camino</sub><br>
journald, Docker, Home Assistant y agentes en un solo lugar, con búsqueda tipo `host:server level:error "timeout"`, facetas, histograma, contexto y en vivo.

</td>
</tr>
</table>

- **Un binario.** Go sin cgo, UI embebida, SQLite adentro. Nada que levantar aparte.
- **Liviano.** Mide caro solo cuando alguien mira; la base tiene un tope (1 GB por defecto) y se poda sola.
- **Todo desde la UI.** Cada setting tiene su explicación; los tokens y claves se guardan aparte y nunca vuelven a la pantalla.

## Instalación

En el server (Linux, con Docker para compilar):

```sh
git clone https://github.com/MartinSchubert04/Sentinel && cd Sentinel
sudo sh deploy/install.sh        # compila, instala /usr/local/bin/sentinel y arranca sentinel.service
tailscale serve --bg 8787        # opcional: publicarlo en tu tailnet
```

O bajá el binario de la [última release](https://github.com/MartinSchubert04/Sentinel/releases/latest) (`linux-amd64`, `linux-arm64`, `windows-amd64`).

En cada equipo que quieras sumar: Settings → Agentes → **Agregar equipo**, que muestra el token y el comando para correr `sentinel agent`.

¿Venís de consumo-pc? `sentinel import-consumo` trae los enchufes y todo el histórico. Detalle en [deploy/README.md](deploy/README.md).

## Configuración

Todo se configura en **Settings**: enchufes, facturas, agentes, apps, retención y tamaño de la base, nombres permitidos. Desde la línea de comandos solo se elige dónde guardar los datos y dónde escuchar:

| Opción | Por defecto | |
|---|---|---|
| `--data` | `/mnt/data/sentinel` | Base (`sentinel.db`) y secretos (`secrets.json`, 0600) |
| `--listen` | `127.0.0.1:8787` | Una o más direcciones `ip:puerto`, separadas por coma |

## Desarrollo

```sh
cd web && npm ci && npm run dev:mock   # UI con datos inventados, sin backend
cd web && npm run build && cd ..       # UI → web/dist (la embebe el binario)
go test ./... && go run ./cmd/sentinel server --data ./data --listen 127.0.0.1:8787
```

Arquitectura, contratos HTTP y protocolo del agente en [`docs/PLAN.md`](docs/PLAN.md); sistema de diseño en [`DESIGN.md`](DESIGN.md).
