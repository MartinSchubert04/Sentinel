<script lang="ts">
  // Diagrama de flujo simple: orígenes a la izquierda, destinos a la derecha, una banda por
  // flujo con grosor proporcional a la medida (velocidad, bytes o conexiones). Los 16 más
  // grandes y el resto junto en "Otros". Un solo color: la identidad la dan los nombres.
  import { bytesText, rateText, num } from "../../lib/format";
  import { endpointIcon } from "../../lib/net";
  import type { NetDevice, NetEndpoint, NetFlow } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let {
    flows,
    measure,
    name,
    devices,
    onopen,
  }: {
    flows: NetFlow[];
    measure: "rate" | "bytes" | "conns";
    name: (e: NetEndpoint) => string;
    devices: Map<string, NetDevice>;
    onopen: (id: string) => void;
  } = $props();

  const TOP = 16;
  const ROW = 26;
  const W = 960;
  const LX = 230; // fin de las etiquetas de la izquierda
  const RX = 690; // comienzo de las de la derecha
  const MAXW = 18;

  const weight = (f: { rate: number | null; bytes: number; conns: number }) => (measure === "rate" ? (f.rate ?? 0) : measure === "bytes" ? f.bytes : f.conns);
  const fmt = (v: number) => (measure === "rate" ? rateText(v) : measure === "bytes" ? bytesText(v) : `${num(v)} ${v === 1 ? tr("conexión") : tr("conexiones")}`);
  const keyOf = (e: NetEndpoint) => (e.kind === "device" && e.device_id ? `d:${e.device_id}` : `${e.kind}:${e.name || e.ip}`);
  const short = (s: string, n = 30) => (s.length > n ? s.slice(0, n - 1) + "…" : s);

  interface Node {
    key: string;
    label: string;
    ep?: NetEndpoint;
    w: number;
    y: number;
  }
  interface Link {
    from: Node;
    to: Node;
    w: number;
    conns: number;
    port?: number;
  }

  const layout = $derived.by(() => {
    const sorted = [...flows].sort((a, b) => weight(b) - weight(a));
    const top = sorted.slice(0, TOP);
    const rest = sorted.slice(TOP);
    const left = new Map<string, Node>();
    const right = new Map<string, Node>();
    const links: Link[] = [];
    const node = (m: Map<string, Node>, key: string, label: string, ep?: NetEndpoint) => {
      let n = m.get(key);
      if (!n) m.set(key, (n = { key, label, ep, w: 0, y: 0 }));
      return n;
    };
    for (const f of top) {
      const a = node(left, keyOf(f.src), name(f.src), f.src);
      const b = node(right, keyOf(f.dst), name(f.dst), f.dst);
      const w = weight(f);
      a.w += w;
      b.w += w;
      links.push({ from: a, to: b, w, conns: f.conns, port: f.dst.port });
    }
    if (rest.length) {
      const w = rest.reduce((s, f) => s + weight(f), 0);
      const c = rest.reduce((s, f) => s + f.conns, 0);
      const a = node(left, "otros", tr("Otros ({0} flujos)", rest.length));
      const b = node(right, "otros", tr("Otros"));
      a.w += w;
      b.w += w;
      links.push({ from: a, to: b, w, conns: c });
    }
    const order = (m: Map<string, Node>) => [...m.values()].sort((a, b) => Number(a.key === "otros") - Number(b.key === "otros") || b.w - a.w);
    const L = order(left);
    const R = order(right);
    L.forEach((n, i) => (n.y = 14 + i * ROW + ROW / 2));
    R.forEach((n, i) => (n.y = 14 + i * ROW + ROW / 2));
    const max = Math.max(1, ...links.map((l) => l.w));
    // Las bandas finas abajo, las gruesas arriba: así se ven todas.
    links.sort((a, b) => a.w - b.w);
    return { L, R, links, max, h: 28 + Math.max(L.length, R.length) * ROW };
  });

  const width = (w: number, max: number) => Math.max(1.5, (w / max) * MAXW);
  const path = (l: Link) => {
    const x1 = LX + 14;
    const x2 = RX - 14;
    const mx = (x1 + x2) / 2;
    return `M${x1},${l.from.y} C${mx},${l.from.y} ${mx},${l.to.y} ${x2},${l.to.y}`;
  };

  let hover = $state<Link | null>(null);
  let hoverKey = $state("");
  const lit = (l: Link) => (hover ? hover === l : hoverKey ? l.from.key === hoverKey || l.to.key === hoverKey : false);
  const dim = $derived(!!hover || !!hoverKey);
</script>

<div class="wrap">
  <svg viewBox="0 0 {W} {layout.h}" role="img" aria-label="Flujo de conexiones del server: orígenes a la izquierda, destinos a la derecha" style="min-width: 640px">
    {#each layout.links as l, i (i)}
      <path
        d={path(l)}
        class="band"
        class:lit={lit(l)}
        class:dim={dim && !lit(l)}
        stroke-width={width(l.w, layout.max)}
        role="presentation"
        onmouseenter={() => (hover = l)}
        onmouseleave={() => (hover = null)}
      >
        <title>{l.from.label} → {l.to.label}{l.port ? ` :${l.port}` : ""}: {fmt(l.w)} ({num(l.conns)} {l.conns === 1 ? tr("conexión") : tr("conexiones")})</title>
      </path>
    {/each}
    {#each layout.L as n (n.key)}
      <g class="node" role="presentation" onmouseenter={() => (hoverKey = n.key)} onmouseleave={() => (hoverKey = "")}>
        <rect x={LX + 6} y={n.y - 8} width="8" height="16" rx="3" />
        <foreignObject x="0" y={n.y - 11} width={LX} height="22">
          {@render label(n, "l")}
        </foreignObject>
      </g>
    {/each}
    {#each layout.R as n (n.key)}
      <g class="node" role="presentation" onmouseenter={() => (hoverKey = n.key)} onmouseleave={() => (hoverKey = "")}>
        <rect x={RX - 14} y={n.y - 8} width="8" height="16" rx="3" />
        <foreignObject x={RX} y={n.y - 11} width={W - RX} height="22">
          {@render label(n, "r")}
        </foreignObject>
      </g>
    {/each}
  </svg>
</div>
{#if hover}
  <p class="readout meta"><strong>{hover.from.label}</strong> → <strong>{hover.to.label}</strong>{hover.port ? ` :${hover.port}` : ""} · <span class="num">{fmt(hover.w)}</span> · {num(hover.conns)} {hover.conns === 1 ? tr("conexión") : tr("conexiones")}</p>
{:else}
  <p class="readout meta">{tr("Pasá el mouse por una banda para ver el detalle. Los valores de cada conexión están en la tabla de abajo.")}</p>
{/if}

{#snippet label(n: Node, side: "l" | "r")}
  {@const Icon = n.ep ? endpointIcon(n.ep, devices) : null}
  <div class="lbl {side}" title={n.ep ? `${n.label}${n.ep.ip ? ` · ${n.ep.ip}` : ""}` : n.label}>
    {#if Icon}<Icon size={12} />{/if}
    {#if n.ep?.kind === "device" && n.ep.device_id}
      <button class="name" onclick={() => onopen(n.ep!.device_id!)}>{short(n.label)}</button>
    {:else}
      <span class="name">{short(n.label)}</span>
    {/if}
    {#if side === "r"}<span class="val num">{fmt(n.w)}</span>{/if}
  </div>
{/snippet}

<style>
  .wrap {
    overflow-x: auto;
    padding: 4px 14px 0;
  }
  svg {
    display: block;
    width: 100%;
    height: auto;
  }
  .band {
    fill: none;
    stroke: var(--s1);
    stroke-opacity: 0.4;
    transition: stroke-opacity 0.12s;
  }
  .band.lit {
    stroke-opacity: 0.85;
  }
  .band.dim {
    stroke-opacity: 0.12;
  }
  .node rect {
    fill: var(--text-3);
  }
  .lbl {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 22px;
    font-size: 12.5px;
    color: var(--text-2);
    white-space: nowrap;
    overflow: hidden;
  }
  .lbl.l {
    justify-content: flex-end;
    padding-right: 4px;
  }
  .lbl.r {
    padding-left: 4px;
  }
  .name {
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
  }
  button.name {
    cursor: pointer;
  }
  button.name:hover {
    text-decoration: underline;
  }
  .val {
    color: var(--text-2);
    font-size: 12px;
  }
  .readout {
    margin: 0;
    padding: 6px 14px 12px;
    font-size: 12px;
  }
  .readout strong {
    color: var(--text);
    font-weight: 550;
  }
</style>
