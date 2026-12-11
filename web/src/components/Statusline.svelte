<script lang="ts">
  // Statusline al estilo lualine (22 px, mono), sin glifos de Nerd Font: bloques de color.
  //   a: el "modo", la vista actual en mayúsculas sobre el acento (RESUMEN, HOSTS…)
  //   b: la ruta (~/hosts/hub)
  //   c: latencia del stream (si se mide) y hora del último dato
  //   alertas: cuántas hay abiertas (link a la vista), con un punto del color de la más grave
  //   nueva: si el server se actualizó mientras la página estaba abierta, un aviso que recarga
  //   x, y: host y versión del server
  //   z: el estado en vivo (rojo y parpadeando si se cortó)
  import { app } from "../lib/app.svelte";
  import { stream } from "../lib/stream.svelte";
  import { tick } from "../lib/now.svelte";
  import { ago, clock } from "../lib/format";
  import { route } from "../lib/router.svelte";
  import { NAV, SETTINGS } from "../lib/nav";
  import { has } from "../lib/app.svelte";
  import { alerts, SEV_LABEL } from "../lib/alerts.svelte";
  import { href } from "../lib/router.svelte";
  import { tr } from "../lib/i18n";

  // tailnet.host ya es el nombre completo de Tailscale (equipo.tailnet.ts.net).
  const host = $derived(app.info ? app.info.tailnet?.host || app.info.hostname : "—");
  const status = $derived(
    stream.status === "live"
      ? { cls: "ok", text: "live" }
      : stream.status === "connecting"
        ? { cls: "info", text: "connecting…" }
        : { cls: "crit", text: "reconnecting…" },
  );
  const lastTitle = $derived(stream.lastTs ? tr("Último dato recibido {0}", ago(stream.lastTs, tick.now)) : tr("Todavía no llegó ningún dato"));
  // La versión del server ya puede traer la "v" (v0.1.2): no se agrega dos veces.
  const vtag = (v: string) => (v.startsWith("v") ? v : `v${v}`);
  const version = $derived(app.info?.version ? vtag(app.info.version) : "—");
  const late = $derived(stream.lastTs > 0 && tick.now - stream.lastTs > 30_000);

  /** La sección de la ruta: la de NAV con el camino más largo que coincide. Así las secciones
   *  nuevas aparecen solas, sin tocar este archivo. */
  const mode = $derived.by(() => {
    const p = route.parts;
    if (p[0] === SETTINGS.path[0]) return SETTINGS.label;
    let best: { label: string; len: number } | null = null;
    for (const n of NAV) {
      if (n.path.length > p.length || !n.path.every((s, i) => p[i] === s)) continue;
      if (!best || n.path.length > best.len) best = { label: n.label, len: n.path.length };
    }
    if (best && (best.len > 0 || p.length === 0)) return best.label;
    return p[0] ?? "Sentinel";
  });
  const path = $derived(route.parts.length ? `~/${route.parts.join("/")}` : "~");
</script>

<footer class="statusline" aria-label={tr("Estado de la conexión")}>
  <span class="seg a" title={tr("Sección actual")}>{mode.toUpperCase()}</span>
  <span class="seg b ellipsis" title={tr("Ruta de esta vista")}>{path}</span>
  <span class="seg c">
    <!-- La latencia solo si se pudo medir (en la misma máquina da 0 y no dice nada). -->
    {#if stream.latency != null && stream.latency >= 1}
      <span title={tr("Demora entre que el server publica un dato y que llega acá")}>lat {stream.latency} ms</span>
      <span class="sep" aria-hidden="true">│</span>
    {/if}
    <span class:late title={lastTitle}>
      last {stream.lastTs ? clock(stream.lastTs) : "—"}{#if late}&nbsp;· {ago(stream.lastTs, tick.now)}{/if}
    </span>
  </span>
  <span class="grow"></span>
  {#if has("alerts") && alerts.ready}
    {@const d = alerts.data}
    {@const firing = d.counts.crit + d.counts.warn + d.counts.info}
    <a
      class="seg al"
      href={href("alertas")}
      title={d.total ? tr("{0} abiertas, {1} firing{2}", d.total, firing, d.top ? tr(" (la más grave: {0})", SEV_LABEL[d.top]) : "") : tr("No hay alertas abiertas")}
    >
      {#if d.total}<span class="dot {firing ? d.top : 'off'}"></span>{d.total} {d.total === 1 ? tr("alerta") : tr("alertas")}{:else}{tr("sin alertas")}{/if}
    </a>
  {/if}
  {#if app.newVersion}
    <button
      type="button"
      class="seg up"
      onclick={() => location.reload()}
      title={tr("El server ya tiene Sentinel {0} y esta página es de la {1}. Recargá para usar la nueva (lo que no guardaste se pierde).", vtag(app.newVersion), version)}
    >
      <span class="dot"></span>update · reload
    </button>
  {/if}
  <span class="seg x ellipsis" title={tr("Server de Sentinel")}>{host}</span>
  <span class="seg y" title={tr("Versión de Sentinel")}>{version}</span>
  <span
    class="seg z {status.cls}"
    title={stream.status === "reconnecting" && stream.downSince ? tr("Sin conexión con el server {0}", ago(stream.downSince, tick.now)) : tr("Conexión en vivo con el server (SSE)")}
  >
    <span class="dot"></span>{status.text}
  </span>
</footer>

<style>
  .statusline {
    display: flex;
    align-items: stretch;
    height: var(--statusline-h);
    flex: none;
    font-family: var(--mono);
    font-size: 11.5px;
    line-height: var(--statusline-h);
    color: var(--text-2);
    background: var(--surface-1);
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
    min-width: 0;
  }
  .a {
    flex: none;
    background: var(--accent);
    color: var(--accent-ink);
    font-weight: 700;
    letter-spacing: 0.04em;
  }
  .b,
  .y {
    flex: none;
    background: var(--surface-3);
    color: var(--text);
  }
  .b {
    max-width: 30vw;
    display: block;
  }
  .c {
    flex: none;
  }
  .x {
    display: block;
    flex: 0 1 auto;
  }
  .sep {
    color: var(--line-strong);
  }
  .grow {
    flex: 1;
  }
  .z {
    flex: none;
    background: var(--surface-3);
    color: var(--text);
    border-left: 1px solid var(--line);
    font-weight: 600;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex: none;
  }
  .z.ok .dot {
    background: var(--ok);
  }
  .z.info .dot {
    background: var(--info);
  }
  /* Cortado: el bloque entero en rojo, como un modo de error. */
  .z.crit {
    background: var(--crit);
    color: var(--bg);
  }
  .z.crit .dot {
    background: var(--bg);
    animation: blink 1.2s steps(2) infinite;
  }
  /* Alertas: el texto en el gris de la barra; solo el punto lleva el color de la severidad. */
  .al {
    flex: none;
    color: var(--text-2);
    text-decoration: none;
  }
  .al:hover {
    color: var(--text);
    background: var(--surface-2);
  }
  .al .dot.crit {
    background: var(--crit);
  }
  .al .dot.warn {
    background: var(--warn);
  }
  .al .dot.info,
  .al .dot.off {
    background: var(--text-3);
  }
  /* Versión nueva: discreto como el de alertas, con el punto en azul de "info". */
  .up {
    flex: none;
    color: var(--text);
    cursor: pointer;
  }
  .up:hover {
    background: var(--surface-2);
  }
  .up:focus-visible {
    outline-offset: -1px;
  }
  .up .dot {
    background: var(--info);
  }
  .late {
    color: var(--warn);
  }
  @keyframes blink {
    50% {
      opacity: 0.3;
    }
  }
  @media (max-width: 640px) {
    .b,
    .x {
      display: none;
    }
  }
</style>
