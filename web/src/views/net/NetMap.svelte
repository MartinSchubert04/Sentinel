<script lang="ts">
  // Mapa de la red con un layout fijo (sin simulación): internet arriba, el router debajo, y
  // los equipos de la LAN en recuadros por tipo colgados de un tronco; el server con sus
  // contenedores en su propio recuadro. Tailscale es otra nube, a la derecha (abajo si no
  // entra), con los equipos que están solo en el tailnet; una línea punteada la une con los
  // equipos de la LAN que también están en el tailnet. Los nodos son botones HTML sobre un
  // SVG con las líneas: el foco, el click y el texto se comportan como en el resto de la UI.
  import { CircleCheck, CircleMinus, Wifi, Cable, Cloud } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { KINDS, kindIcon, kindLabel } from "../../lib/net";
  import type { NetDevice, NetMap, NetMapEdge, NetMapNode } from "../../lib/types";

  let { devices, onopen }: { devices: Map<string, NetDevice>; onopen: (id: string) => void } = $props();

  const map = resource(() => get<NetMap>("/api/net/map"), { every: 60_000 });
  // Cuando cambia la lista de equipos (net.devices), se vuelve a pedir el mapa.
  let sig = "";
  $effect(() => {
    const s = [...devices.values()].map((d) => `${d.id}${d.online}${d.kind}${d.name}`).join();
    if (sig && s !== sig) map.reload();
    sig = s;
  });

  let width = $state(1000);

  // Medidas del layout (px).
  const CW = 104; // ancho de una celda
  const CH = 86; // alto de una celda
  const PAD = 10; // relleno de un recuadro
  const HEAD = 24; // título del recuadro
  const GAP = 18; // entre recuadros
  const TOP = 8;

  interface Box {
    id: string;
    title: string;
    sub: string;
    x: number;
    y: number;
    w: number;
    h: number;
    nodes: { n: NetMapNode; x: number; y: number; small?: boolean }[];
    kind: "lan" | "server" | "tailnet";
  }

  const layout = $derived.by(() => {
    const m = map.data;
    if (!m) return null;
    const byId = new Map(m.nodes.map((n) => [n.id, n]));
    const internet = m.nodes.find((n) => n.kind === "internet");
    const cloud = m.nodes.find((n) => n.kind === "tailnet");
    const uplink = m.edges.find((e) => e.kind === "uplink");
    const router = (uplink && byId.get(uplink.to)) || m.nodes.find((n) => n.kind === "router" && n.group === "lan");
    const server = m.nodes.find((n) => n.group === "server" && n.kind === "server");
    const containers = m.nodes.filter((n) => n.kind === "container");
    const lan = m.nodes.filter((n) => n.group === "lan" && n !== router);
    const tsOnly = m.nodes.filter((n) => n.group === "tailnet" && n !== cloud);
    const link = new Map<string, NetMapEdge>();
    for (const e of m.edges) if (router && e.from === router.id) link.set(e.to, e);
    const inTailnet = new Set(m.edges.filter((e) => e.kind === "tailnet").map((e) => (e.from === cloud?.id ? e.to : e.from)));

    const avail = Math.max(240, width - 30); // sin el relleno del panel
    const wide = avail >= 950 && tsOnly.length > 0;
    const sideW = wide ? CW * 2 + PAD * 2 : 0;
    const mainW = Math.max(CW + PAD * 2, avail - (wide ? sideW + GAP * 2 : 0));
    const maxCols = Math.max(1, Math.floor((mainW - PAD * 2) / CW));

    // Recuadros: el server primero, después cada tipo en el orden de siempre.
    const specs: { id: string; title: string; nodes: NetMapNode[]; kind: Box["kind"]; small?: NetMapNode[] }[] = [];
    if (server) specs.push({ id: "server", title: server.name, nodes: [server], small: containers, kind: "server" });
    const kinds = [...KINDS, ...new Set(lan.map((n) => n.kind as string).filter((k) => !(KINDS as string[]).includes(k)))];
    for (const k of kinds) {
      const ns = lan.filter((n) => n.kind === k).sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name, "es", { numeric: true }));
      if (ns.length) specs.push({ id: `k:${k}`, title: k === "router" ? "Routers y repetidores" : kindLabel(k), nodes: ns, kind: "lan" });
    }
    if (!wide && tsOnly.length) specs.push({ id: "tailnet", title: "Solo en el tailnet", nodes: tsOnly, kind: "tailnet" });

    // Fila de arriba: internet, router (y la nube a la derecha si hay columna).
    const cx = mainW / 2;
    const topY = TOP;
    const routerY = topY + CH + 18;
    const firstRow = routerY + CH + 40;

    const boxes: Box[] = [];
    let x = 0;
    let y = firstRow;
    let rowH = 0;
    const rows: { y: number; boxes: Box[] }[] = [{ y, boxes: [] }];
    for (const s of specs) {
      const smallCols = s.small?.length ? Math.min(maxCols, Math.max(1, Math.ceil(s.small.length / 2))) : 0;
      const cols = Math.min(maxCols, Math.max(s.nodes.length, smallCols), s.kind === "server" ? Math.max(2, smallCols) : 6);
      const rowsBig = Math.ceil(s.nodes.length / cols);
      const rowsSmall = s.small?.length ? Math.ceil(s.small.length / Math.max(1, Math.floor((cols * CW) / 96))) : 0;
      // Que el título entre: un recuadro de un solo equipo es más angosto que "Raspberry Pi 1 de 1".
      const titleW = (s.kind === "server" ? s.title.length + 16 : s.title.length + 8) * 7.4 + PAD * 2 + 8;
      const w = Math.min(Math.max(cols * CW + PAD * 2, titleW), mainW);
      const h = HEAD + rowsBig * CH + rowsSmall * 40 + PAD + (rowsSmall ? 6 : 0);
      if (x > 0 && x + w > mainW) {
        x = 0;
        y += rowH + GAP + 22;
        rowH = 0;
        rows.push({ y, boxes: [] });
      }
      const b: Box = { id: s.id, title: s.title, sub: "", x, y, w, h, nodes: [], kind: s.kind };
      s.nodes.forEach((n, i) => b.nodes.push({ n, x: x + PAD + (i % cols) * CW, y: y + HEAD + Math.floor(i / cols) * CH }));
      if (s.small?.length) {
        const per = Math.max(1, Math.floor((cols * CW) / 96));
        const sy = y + HEAD + rowsBig * CH + 6;
        s.small.forEach((n, i) => b.nodes.push({ n, x: x + PAD + (i % per) * 96, y: sy + Math.floor(i / per) * 40, small: true }));
      }
      const on = s.nodes.filter((n) => n.online).length;
      b.sub = s.kind === "server" ? `${s.small?.length ?? 0} contenedores` : `${on} de ${s.nodes.length}`;
      boxes.push(b);
      rows[rows.length - 1].boxes.push(b);
      x += w + GAP;
      rowH = Math.max(rowH, h);
    }
    const mainH = y + rowH + 12;

    // Columna de Tailscale.
    let side: Box | null = null;
    const cloudPos = wide ? { x: mainW + GAP * 2 + sideW / 2 - CW / 2, y: topY } : { x: mainW - CW, y: topY };
    if (wide) {
      const sx = mainW + GAP * 2;
      side = { id: "tailnet", title: "Solo en el tailnet", sub: "", x: sx, y: routerY, w: sideW, h: 0, nodes: [], kind: "tailnet" };
      tsOnly
        .sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name, "es"))
        .forEach((n, i) => side!.nodes.push({ n, x: sx + PAD + (i % 2) * CW, y: routerY + HEAD + Math.floor(i / 2) * CH }));
      side.h = HEAD + Math.ceil(tsOnly.length / 2) * CH + PAD;
      side.sub = `${tsOnly.filter((n) => n.online).length} de ${tsOnly.length}`;
    }
    const totalW = wide ? mainW + GAP * 2 + sideW : mainW;
    const totalH = Math.max(mainH, side ? side.y + side.h + 12 : 0);

    // Posición del centro del ícono de cada nodo (para las líneas).
    const pos = new Map<string, { x: number; y: number }>();
    for (const b of [...boxes, ...(side ? [side] : [])]) for (const p of b.nodes) pos.set(p.n.id, { x: p.x + (p.small ? 18 : CW / 2), y: p.y + (p.small ? 18 : 22) });
    if (internet) pos.set(internet.id, { x: cx, y: topY + 22 });
    if (router) pos.set(router.id, { x: cx, y: routerY + 22 });
    if (cloud) pos.set(cloud.id, { x: cloudPos.x + CW / 2, y: cloudPos.y + 22 });

    // Tronco: router → bus de cada fila → cada recuadro.
    const lines: string[] = [];
    const spineX = 4;
    if (router && rows[0].boxes.length) {
      const busY = (r: { y: number }) => r.y - 14;
      lines.push(`M${cx},${routerY + 44} V${busY(rows[0])}`);
      for (const r of rows) {
        if (!r.boxes.length) continue;
        const xs = r.boxes.map((b) => b.x + b.w / 2);
        const lo = Math.min(spineX, ...xs);
        const hi = Math.max(cx, ...xs);
        lines.push(`M${lo},${busY(r)} H${hi}`);
        for (const b of r.boxes) lines.push(`M${b.x + b.w / 2},${busY(r)} V${b.y}`);
      }
      if (rows.length > 1) lines.push(`M${spineX},${busY(rows[0])} V${busY(rows[rows.length - 1])}`);
    }
    // Uplink internet → router.
    const up = internet && router ? `M${cx},${topY + 44} V${routerY}` : "";
    // Tailscale: nube → columna (o recuadro) y líneas punteadas a los de la LAN que también están.
    const dashed: string[] = [];
    if (cloud) {
      const c = pos.get(cloud.id)!;
      const tBox = side ?? boxes.find((b) => b.id === "tailnet");
      if (tBox) dashed.push(`M${c.x},${c.y + 22} L${tBox.x + tBox.w / 2},${tBox.y}`);
      // Los de la LAN que también están en el tailnet llevan la nubecita: con una línea a cada
      // uno el mapa se llena de rayas.
      if (internet) dashed.push(`M${cx + 30},${topY + 22} H${c.x - 30}`);
    }
    return { boxes, side, internet, router, cloud, cloudPos, cx, topY, routerY, totalW, totalH, lines, up, dashed, link, inTailnet, server };
  });

  const ok = (n: NetMapNode) => n.online;
  function title(n: NetMapNode): string {
    const d = n.device_id ? devices.get(n.device_id) : undefined;
    const parts = [n.name, n.online ? "Conectado" : "Desconectado"];
    if (n.ip) parts.push(n.ip);
    if (d?.vendor) parts.push(d.vendor);
    if (n.kind !== "container" && n.kind !== "internet" && n.kind !== "tailnet") parts.push(kindLabel(d?.kind ?? n.kind));
    return parts.join("\n");
  }
</script>

{#if map.error && !map.data}
  <Banner text="No se pudo armar el mapa: {map.error}" retry={map.reload} />
{:else}
  <section class="panel mapwrap" bind:clientWidth={width}>
    {#if !layout}
      <span class="skeleton" style="height: 420px; margin: 12px"></span>
    {:else}
      {@const L = layout}
      <div class="canvas" style="width: {L.totalW}px; height: {L.totalH}px">
        <svg width={L.totalW} height={L.totalH} aria-hidden="true">
          {#if L.up}<path d={L.up} class="ln strong" />{/if}
          {#each L.lines as d, i (i)}<path {d} class="ln" />{/each}
          {#each L.dashed as d, i (i)}<path {d} class="ln dash" />{/each}
          {#each L.boxes as b (b.id)}
            <rect x={b.x + 0.5} y={b.y + 0.5} width={b.w - 1} height={b.h - 1} rx="9" class="box" class:srv={b.kind === "server"} />
          {/each}
          {#if L.side}<rect x={L.side.x + 0.5} y={L.side.y + 0.5} width={L.side.w - 1} height={L.side.h - 1} rx="9" class="box ts" />{/if}
        </svg>

        {#each [...L.boxes, ...(L.side ? [L.side] : [])] as b (b.id)}
          <div class="btitle" style="left: {b.x + 10}px; top: {b.y + 5}px; max-width: {b.w - 20}px">
            <span class="ellipsis">{b.title}</span><span class="meta num">{b.sub}</span>
          </div>
          {#each b.nodes as p (p.n.id)}
            {@const n = p.n}
            {@const Icon = kindIcon(n.kind)}
            {@const d = n.device_id ? devices.get(n.device_id) : undefined}
            {@const e = L.link.get(n.id)}
            {#if p.small}
              <div class="cnt" class:off={!ok(n)} style="left: {p.x}px; top: {p.y}px" title={title(n)}>
                <Icon size={13} />
                <span class="ellipsis">{n.name}</span>
              </div>
            {:else}
              <button class="node" class:off={!ok(n)} style="left: {p.x}px; top: {p.y}px" title={title(n)} onclick={() => n.device_id && onopen(n.device_id)} disabled={!n.device_id}>
                <span class="ico">
                  <Icon size={18} />
                  <span class="st" class:on={ok(n)} aria-hidden="true">{#if ok(n)}<CircleCheck size={11} />{:else}<CircleMinus size={11} />{/if}</span>
                  {#if e?.kind === "wifi" || e?.kind === "wired"}<span class="lk" aria-hidden="true">{#if e.kind === "wifi"}<Wifi size={10} />{:else}<Cable size={10} />{/if}</span>{/if}
                  {#if L.inTailnet.has(n.id) && n.group !== "tailnet"}<span class="tsb" aria-hidden="true"><Cloud size={10} /></span>{/if}
                </span>
                <span class="nm">{d?.name ?? n.name}</span>
                <span class="ip" title={e?.label ? `${e.label} según el router` : undefined}>{n.ip ?? ""}</span>
                <span class="sr-only">{ok(n) ? "Conectado" : "Desconectado"}</span>
              </button>
            {/if}
          {/each}
        {/each}

        {#if L.internet}
          {@const I = kindIcon("internet")}
          <div class="node top" style="left: {L.cx - CW / 2}px; top: {L.topY}px" title="Internet">
            <span class="ico"><I size={18} /></span>
            <span class="nm">Internet</span>
          </div>
        {/if}
        {#if L.router}
          {@const R = L.router}
          {@const RI = kindIcon("router")}
          <button class="node top" class:off={!R.online} style="left: {L.cx - CW / 2}px; top: {L.routerY}px" title={title(R)} onclick={() => R.device_id && onopen(R.device_id)} disabled={!R.device_id}>
            <span class="ico router">
              <RI size={18} />
              <span class="st" class:on={R.online} aria-hidden="true">{#if R.online}<CircleCheck size={11} />{:else}<CircleMinus size={11} />{/if}</span>
            </span>
            <span class="nm">{R.name}</span>
            <span class="ip">{R.ip ?? ""}</span>
          </button>
        {/if}
        {#if L.cloud}
          {@const C = kindIcon("tailnet")}
          <div class="node top" style="left: {L.cloudPos.x}px; top: {L.cloudPos.y}px" title="Tailscale: la red privada entre equipos, aparte de la LAN">
            <span class="ico"><C size={18} /></span>
            <span class="nm">Tailscale</span>
          </div>
        {/if}
      </div>
      <div class="legend meta">
        <span><CircleCheck size={12} /> conectado</span>
        <span><CircleMinus size={12} /> desconectado</span>
        <span><Wifi size={12} /> Wi-Fi según el router</span>
        <span><Cable size={12} /> cable según el router</span>
        <span><Cloud size={12} /> también en el tailnet</span>
        <span>Las líneas muestran cómo se conecta cada recuadro, no el tráfico.</span>
      </div>
    {/if}
  </section>
{/if}

<style>
  .mapwrap {
    overflow-x: auto;
    padding: 14px;
  }
  .canvas {
    position: relative;
  }
  svg {
    position: absolute;
    inset: 0;
    overflow: visible;
  }
  .ln {
    fill: none;
    stroke: var(--line-strong);
    stroke-width: 1.5;
  }
  .ln.strong {
    stroke: var(--text-3);
  }
  .ln.dash {
    stroke: var(--text-3);
    stroke-dasharray: 4 4;
    opacity: 0.6;
  }
  .box {
    fill: var(--surface-1);
    stroke: var(--line);
  }
  .box.srv {
    fill: color-mix(in srgb, var(--surface-3) 45%, var(--surface-1));
    stroke: var(--line-strong);
  }
  .box.ts {
    stroke-dasharray: 5 4;
    stroke: var(--line-strong);
  }
  .btitle {
    position: absolute;
    display: flex;
    gap: 8px;
    align-items: baseline;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-2);
    white-space: nowrap;
  }
  .btitle .meta {
    text-transform: none;
    letter-spacing: 0;
    font-weight: 400;
  }
  .node {
    position: absolute;
    width: 104px;
    height: 80px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    padding: 0 4px;
    background: none;
    border: 0;
    border-radius: var(--radius-sm);
    color: var(--text);
    font: inherit;
    cursor: pointer;
    text-align: center;
  }
  .node:disabled,
  div.node {
    cursor: default;
  }
  button.node:not(:disabled):hover {
    background: var(--hover);
  }
  .ico {
    position: relative;
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    margin-top: 2px;
    flex: none;
    border-radius: 11px;
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    color: var(--text);
  }
  .ico.router {
    border-color: var(--accent);
  }
  .off .ico {
    color: var(--text-3);
    border-style: dashed;
  }
  .st {
    position: absolute;
    right: -5px;
    bottom: -5px;
    display: grid;
    place-items: center;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    background: var(--surface-1);
    color: var(--off);
  }
  .st.on {
    color: var(--ok);
  }
  .lk,
  .tsb {
    position: absolute;
    display: grid;
    place-items: center;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    background: var(--surface-1);
    color: var(--text-2);
  }
  .lk {
    left: -5px;
    bottom: -5px;
  }
  .tsb {
    right: -5px;
    top: -5px;
  }
  .nm {
    max-width: 100%;
    font-size: 12px;
    font-weight: 550;
    line-height: 1.25;
    overflow: hidden;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    word-break: break-word;
    margin-top: 3px;
  }
  .off .nm {
    color: var(--text-2);
    font-weight: 450;
  }
  .ip {
    font-family: var(--mono);
    font-size: 10.5px;
    color: var(--text-3);
    white-space: nowrap;
  }
  .cnt {
    position: absolute;
    display: flex;
    align-items: center;
    gap: 6px;
    width: 92px;
    height: 32px;
    padding: 0 8px;
    border: 1px solid var(--line);
    border-radius: 7px;
    background: var(--surface-1);
    font-size: 11.5px;
    color: var(--text-2);
  }
  .cnt.off {
    border-style: dashed;
    color: var(--text-3);
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    margin-top: 10px;
    padding-top: 10px;
    border-top: 1px solid var(--line);
    font-size: 12px;
  }
  .legend span {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
</style>
