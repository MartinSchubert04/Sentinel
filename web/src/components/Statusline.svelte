<script lang="ts">
  // Línea de estado fija abajo (24 px, mono): stream, latencia (si se mide), último dato, host, versión.
  import { app } from "../lib/app.svelte";
  import { stream } from "../lib/stream.svelte";
  import { tick } from "../lib/now.svelte";
  import { ago, clock } from "../lib/format";

  // tailnet.host ya es el nombre completo de Tailscale (equipo.tailnet.ts.net).
  const host = $derived(app.info ? (app.info.tailnet?.host || app.info.hostname) : "—");
  const status = $derived(
    stream.status === "live"
      ? { cls: "ok", text: "En vivo" }
      : stream.status === "connecting"
        ? { cls: "info", text: "Conectando…" }
        : { cls: "crit", text: "Reconectando…" },
  );
  const lastTitle = $derived(stream.lastTs ? `Último dato recibido ${ago(stream.lastTs, tick.now)}` : "Todavía no llegó ningún dato");
  // La versión del server ya puede traer la "v" (v0.1.2): no se agrega dos veces.
  const version = $derived(app.info?.version ? (app.info.version.startsWith("v") ? app.info.version : `v${app.info.version}`) : "—");
  const late = $derived(stream.lastTs > 0 && tick.now - stream.lastTs > 30_000);
</script>

<footer class="statusline" aria-label="Estado de la conexión">
  <span class="seg" title={stream.status === "reconnecting" && stream.downSince ? `Sin conexión con el server ${ago(stream.downSince, tick.now)}` : "Conexión en vivo con el server (SSE)"}>
    <span class="dot {status.cls}"></span>{status.text}
  </span>
  <!-- La latencia solo si se pudo medir (en la misma máquina da 0 y no dice nada). -->
  {#if stream.latency != null && stream.latency >= 1}
    <span class="seg" title="Demora entre que el server publica un dato y que llega acá">lat {stream.latency} ms</span>
  {/if}
  <span class="seg" class:late title={lastTitle}>
    últ {stream.lastTs ? clock(stream.lastTs) : "—"}{#if late}&nbsp;· {ago(stream.lastTs, tick.now)}{/if}
  </span>
  <span class="grow"></span>
  <span class="seg" title="Server de Sentinel">{host}</span>
  <span class="seg" title="Versión de Sentinel">{version}</span>
</footer>

<style>
  .statusline {
    display: flex;
    align-items: stretch;
    height: var(--statusline-h);
    flex: none;
    font-family: var(--mono);
    font-size: 11.5px;
    color: var(--text-2);
    background: var(--sidebar);
    border-top: 1px solid var(--line);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
  }
  .seg {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    border-right: 1px solid var(--line);
  }
  .grow {
    flex: 1;
  }
  .grow + .seg {
    border-left: 1px solid var(--line);
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
  }
  .dot.ok {
    background: var(--ok);
  }
  .dot.info {
    background: var(--info);
  }
  .dot.crit {
    background: var(--crit);
    animation: blink 1.2s steps(2) infinite;
  }
  .late {
    color: var(--warn);
  }
  @keyframes blink {
    50% {
      opacity: 0.3;
    }
  }
</style>
