<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/brand/logo-light.svg">
  <img alt="Sentinel" src="docs/brand/logo-dark.svg" height="88">
</picture>

[![CI](https://img.shields.io/github/actions/workflow/status/MartinSchubert04/Sentinel/ci.yml?branch=main&style=flat-square&label=CI&logo=githubactions&logoColor=white)](https://github.com/MartinSchubert04/Sentinel/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/MartinSchubert04/Sentinel?style=flat-square&color=6ee7b7&label=release)](https://github.com/MartinSchubert04/Sentinel/releases/latest)
![Go](https://img.shields.io/github/go-mod/go-version/MartinSchubert04/Sentinel?style=flat-square&logo=go&logoColor=white&color=00ADD8&label=Go)

<img alt="Sentinel overview page" src="docs/brand/screenshot.png" width="900">

<sub>Screenshot uses made-up data.</sub>

</div>

Sentinel is the monitor I run for the machines at home. It tracks power usage and the
electricity bill, the hosts, the apps running on the server, Home Assistant, the network and
the logs. It's a single Go binary with SQLite and a Svelte UI built in, and it replaced
Beszel, Dozzle, Glances and Dashy on my server.

The UI comes in Spanish (Argentina) and English; switch it in Settings → General → Language.
Alert notifications follow the same setting.

## What it does

- **Power and bill.** Live readings from Tuya smart plugs over the local network, history by
  hour, day and month, and cost per device. Upload the bill PDF and it pulls out the prices
  (subsidized and not), the subsidy cap and the taxes, so it can tell you what the next kWh
  actually costs, project the next bill and warn you before you go over the cap.
- **Hosts.** Per-core CPU, memory breakdown, GPU, temperatures, fans, disks, network,
  processes and containers. The server measures itself; other machines run `sentinel agent`,
  which is light enough for a Raspberry Pi.
- **ESP32 boards.** Boards running [sentinel-esp](https://github.com/MartinSchubert04/sentinel-esp)
  show up as hosts, with their logs, and update over WiFi: send the firmware from PlatformIO,
  upload a `.bin`, build it from GitHub or go back to an earlier one. A firmware that can't
  reach Sentinel rolls back by itself.
- **Apps.** Everything running on the server, in Docker or not, grouped by Compose project,
  with a Tailscale link to open each one and its status.
- **Home Assistant.** Live entity states over the WebSocket API, plus which integrations or
  entities are down. It also pushes host data and the real tariff back to Home Assistant,
  using the same names as the Glances integration.
- **Network.** Devices on the network, who's online, DNS queries per device (from AdGuard)
  and the server's live connections.
- **Logs.** journald, Docker, Home Assistant and agent logs in one place, with queries like
  `host:server level:error "timeout"`, facets, a histogram and live tail.
- **Alerts.** Host down, disk or temperature too high, app down, broken Home Assistant
  integration, subsidy cap reached, errors in the logs. Each rule has a threshold, a duration
  and a mute; notifications go to Home Assistant, ntfy, Telegram, WhatsApp or a webhook.

The database has a size cap (1 GB by default) and old data gets pruned to stay under it.
Expensive measurements only run while someone has the page open.

## Install

On the server (Linux, Docker is only needed to build):

```sh
git clone https://github.com/MartinSchubert04/Sentinel && cd Sentinel
sudo sh deploy/install.sh        # builds, installs /usr/local/bin/sentinel, starts sentinel.service
tailscale serve --bg 8787        # optional: expose it on your tailnet
```

Or grab a binary from the [latest release](https://github.com/MartinSchubert04/Sentinel/releases/latest)
(`linux-amd64`, `linux-arm64`, `windows-amd64`).

To add another machine, go to Settings → Agentes → Agregar equipo. It shows the token and the
command to run `sentinel agent` there.

Coming from consumo-pc? `sentinel import-consumo` brings over the plugs and all the history.
More in [deploy/README.md](deploy/README.md).

## Configuration

Almost everything is set from the Settings page: plugs, bills, agents, apps, retention,
database size. Tokens and passwords are stored separately and never sent back to the browser.

The command line only takes two flags:

| Flag | Default | |
|---|---|---|
| `--data` | `/mnt/data/sentinel` | Database (`sentinel.db`) and secrets (`secrets.json`, 0600) |
| `--listen` | `127.0.0.1:8787` | One or more `ip:port` addresses, comma-separated |

## Development

```sh
cd web && npm ci && npm run dev:mock   # UI with fake data, no backend
cd web && npm run build && cd ..       # UI → web/dist (embedded in the binary)
go test ./... && go run ./cmd/sentinel server --data ./data --listen 127.0.0.1:8787
```

Architecture, HTTP API and agent protocol: [`docs/PLAN.md`](docs/PLAN.md) (Spanish).
UI design: [`DESIGN.md`](DESIGN.md) (Spanish).
