<script lang="ts">
  // Mapa de la red, todo con CSS (sin medir anchos con JS): internet arriba, el router debajo
  // y la LAN en un recuadro con una tarjeta por tipo que se acomodan solas (flex-wrap). El
  // server va primero, a lo ancho, con sus containers agrupados por proyecto de compose.
  // Tailscale es otra nube al lado de internet (la línea punteada: va por internet) y los
  // equipos que están solo en el tailnet van en su propio recuadro punteado, abajo. Las líneas
  // unen solo cosas reales (internet → router → LAN) y nunca cruzan tarjetas. Si algo no
  // entra, el panel se desplaza de costado en vez de cortarse.
  import { CircleCheck, CircleMinus, Wifi, Cable, Cloud, Container, Boxes, ChevronDown, ChevronRight } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { KINDS, kindIcon, kindLabel, serviceName } from "../../lib/net";
  import type { NetDevice, NetMap, NetMapEdge, NetMapNode } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { devices, onopen }: { devices: Map<string, NetDevice>; onopen: (id: string) => void } = $props();

  const map = resource(() => get<NetMap>("/api/net/map"), { every: 60_000 });
  // Cuando cambia la lista de equipos (net.devices), se vuelve a pedir el mapa.
  let sig = "";
  $effect(() => {
    const s = [...devices.values()].map((d) => `${d.id}${d.online}${d.kind}${d.name}`).join();
    if (sig && s !== sig) map.reload();
    sig = s;
  });

  const byName = (a: NetMapNode, b: NetMapNode) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name, "es", { numeric: true });

  /** Un chip de containers: uno suelto, o un proyecto de compose con los suyos. */
  interface Chip {
    key: string;
    label: string;
    items: NetMapNode[];
    project: boolean;
  }

  const layout = $derived.by(() => {
    const m = map.data;
    if (!m) return null;
    const byId = new Map(m.nodes.map((n) => [n.id, n]));
    const internet = m.nodes.find((n) => n.kind === "internet");
    const cloud = m.nodes.find((n) => n.kind === "tailnet");
    const uplink = m.edges.find((e) => e.kind === "uplink");
    const router = (uplink && byId.get(uplink.to)) || m.nodes.find((n) => n.kind === "router" && n.group === "lan");
    const server = m.nodes.find((n) => n.group === "server" && n.kind !== "container");
    const containers = m.nodes.filter((n) => n.kind === "container");
    const lan = m.nodes.filter((n) => n.group === "lan" && n !== router);
    const tsOnly = m.nodes.filter((n) => n.group === "tailnet" && n !== cloud).sort(byName);
    const link = new Map<string, NetMapEdge>();
    for (const e of m.edges) if (router && e.from === router.id) link.set(e.to, e);
    const inTailnet = new Set(m.edges.filter((e) => e.kind === "tailnet").map((e) => (e.from === cloud?.id ? e.to : e.from)));

    const kinds = [...KINDS, ...new Set(lan.map((n) => n.kind as string).filter((k) => !(KINDS as string[]).includes(k)))];
    const groups = kinds
      .map((k) => ({ kind: k, title: k === "router" ? tr("Routers y repetidores") : kindLabel(k), nodes: lan.filter((n) => n.kind === k).sort(byName) }))
      .filter((g) => g.nodes.length);

    // Containers: los de un mismo proyecto de compose van en un chip con la cuenta.
    const byProject = new Map<string, NetMapNode[]>();
    const chips: Chip[] = [];
    for (const c of containers) {
      if (c.project) byProject.set(c.project, [...(byProject.get(c.project) ?? []), c]);
      else chips.push({ key: c.id, label: c.name, items: [c], project: false });
    }
    for (const [p, items] of byProject) {
      items.sort((a, b) => serviceName(a).localeCompare(serviceName(b), "es", { numeric: true }));
      if (items.length > 1) chips.push({ key: `p:${p}`, label: p, items, project: true });
      // Un proyecto de un solo container: el nombre del proyecto (el completo, en el title).
      else chips.push({ key: items[0].id, label: p, items, project: false });
    }
    chips.sort((a, b) => a.label.localeCompare(b.label, "es", { numeric: true }));

    const lanAll = [...(server ? [server] : []), ...lan];
    return { internet, cloud, router, server, containers, chips, groups, tsOnly, link, inTailnet, lanOn: lanAll.filter((n) => n.online).length, lanAll: lanAll.length };
  });

  let open = $state<Record<string, boolean>>({});

  function title(n: NetMapNode): string {
    const d = n.device_id ? devices.get(n.device_id) : undefined;
    const parts = [d?.name ?? n.name, n.online ? "Online" : "Offline"];
    if (n.ip) parts.push(n.ip);
    if (d?.vendor) parts.push(d.vendor);
    if (n.kind !== "container" && n.kind !== "internet" && n.kind !== "tailnet") parts.push(kindLabel(d?.kind ?? n.kind));
    const e = layout?.link.get(n.id);
    if (e?.label) parts.push(tr("{0} según el router", e.label));
    if (layout?.inTailnet.has(n.id) && n.group !== "tailnet") parts.push(tr("También en el tailnet"));
    return parts.join("\n");
  }
  function ctrTitle(n: NetMapNode): string {
    return [n.name, n.project ? tr("Proyecto de compose: {0}", n.project) : tr("Container suelto (sin compose)"), n.service ? tr("Servicio: {0}", n.service) : "", n.ip ?? ""].filter(Boolean).join("\n");
  }
  function projTitle(c: Chip): string {
    return tr("Proyecto de compose {0}: {1} containers\n{2}\n\n{3}", c.label, c.items.length, c.items.map((n) => n.name).join("\n"), open[c.key] ? tr("Click para juntarlos") : tr("Click para ver cada uno"));
  }
</script>

{#snippet node(n: NetMapNode, top = false)}
  {@const Icon = kindIcon(n.kind)}
  {@const d = n.device_id ? devices.get(n.device_id) : undefined}
  {@const e = layout?.link.get(n.id)}
  <button class="node" class:off={!n.online} class:top title={title(n)} onclick={() => n.device_id && onopen(n.device_id)} disabled={!n.device_id}>
    <span class="ico" class:router={n.kind === "router" && top}>
      <Icon size={18} />
      <span class="st" class:on={n.online} aria-hidden="true">{#if n.online}<CircleCheck size={11} />{:else}<CircleMinus size={11} />{/if}</span>
      {#if e?.kind === "wifi" || e?.kind === "wired"}<span class="lk" aria-hidden="true">{#if e.kind === "wifi"}<Wifi size={10} />{:else}<Cable size={10} />{/if}</span>{/if}
      {#if layout?.inTailnet.has(n.id) && n.group !== "tailnet"}<span class="tsb" aria-hidden="true"><Cloud size={10} /></span>{/if}
    </span>
    <span class="nm">{d?.name ?? n.name}</span>
    <span class="ip">{n.ip ?? ""}</span>
    <span class="sr-only">{n.online ? "Online" : "Offline"}</span>
  </button>
{/snippet}

{#snippet ctr(n: NetMapNode, label: string)}
  <span class="cnt" title={ctrTitle(n)}>
    <Container size={13} aria-hidden="true" />
    <span class="ellipsis">{label}</span>
  </span>
{/snippet}

{#if map.error && !map.data}
  <Banner text={tr("No se pudo armar el mapa: {0}", map.error)} retry={map.reload} />
{:else}
  <section class="panel mapwrap">
    {#if !layout}
      <span class="skeleton" style="height: 420px"></span>
    {:else}
      {@const L = layout}
      <div class="map">
        <div class="toprow">
          <span></span>
          {#if L.internet}
            {@const I = kindIcon("internet")}
            <div class="node top static" title="Internet">
              <span class="ico"><I size={18} /></span>
              <span class="nm">Internet</span>
            </div>
          {/if}
          <div class="side">
            {#if L.cloud}
              {@const C = kindIcon("tailnet")}
              <span class="dash" aria-hidden="true"></span>
              <div class="node top static cloud" title={tr("Tailscale: la red privada entre equipos, aparte de la LAN. Va por internet.")}>
                <span class="ico"><C size={18} /></span>
                <span class="nm">Tailscale</span>
              </div>
            {/if}
          </div>
        </div>

        {#if L.router}
          <span class="vline" aria-hidden="true"></span>
          {@render node(L.router, true)}
        {/if}
        <span class="vline" aria-hidden="true"></span>

        <div class="lan">
          <div class="lanhead"><span class="ttl">LAN</span><span class="meta num">{tr("{0} de {1} online", L.lanOn, L.lanAll)}</span></div>
          <div class="cards">
            {#if L.server}
              <div class="card srv">
                <div class="head"><span class="ttl ellipsis">{L.server.name}</span><span class="meta num">{L.containers.length} {L.containers.length === 1 ? "container" : "containers"}</span></div>
                <div class="srvbody">
                  <div class="nodes">{@render node(L.server)}</div>
                  {#if L.chips.length}
                    <div class="chips" aria-label={tr("Containers del server")}>
                      {#each L.chips as c (c.key)}
                        {#if !c.project}
                          {@render ctr(c.items[0], c.label)}
                        {:else if open[c.key]}
                          <div class="proj">
                            <button class="cnt pj" aria-expanded="true" title={projTitle(c)} onclick={() => (open[c.key] = false)}>
                              <ChevronDown size={12} aria-hidden="true" /><Boxes size={13} aria-hidden="true" />
                              <span class="ellipsis">{c.label}</span><span class="n num">·{c.items.length}</span>
                            </button>
                            {#each c.items as n (n.id)}{@render ctr(n, serviceName(n))}{/each}
                          </div>
                        {:else}
                          <button class="cnt pj" aria-expanded="false" title={projTitle(c)} onclick={() => (open[c.key] = true)}>
                            <ChevronRight size={12} aria-hidden="true" /><Boxes size={13} aria-hidden="true" />
                            <span class="ellipsis">{c.label}</span><span class="n num">·{c.items.length}</span>
                          </button>
                        {/if}
                      {/each}
                    </div>
                  {/if}
                </div>
              </div>
            {/if}
            {#each L.groups as g (g.kind)}
              <div class="card" style="--n: {g.nodes.length}">
                <div class="head"><span class="ttl ellipsis">{g.title}</span><span class="meta num">{tr("{0} de {1}", g.nodes.filter((n) => n.online).length, g.nodes.length)}</span></div>
                <div class="nodes">{#each g.nodes as n (n.id)}{@render node(n)}{/each}</div>
              </div>
            {/each}
          </div>
        </div>

        {#if L.tsOnly.length}
          <div class="lan ts">
            <div class="lanhead"><Cloud size={12} aria-hidden="true" /><span class="ttl">{tr("Solo en el tailnet")}</span><span class="meta num">{tr("{0} de {1} online", L.tsOnly.filter((n) => n.online).length, L.tsOnly.length)}</span></div>
            <div class="nodes">{#each L.tsOnly as n (n.id)}{@render node(n)}{/each}</div>
          </div>
        {/if}
      </div>
      <div class="legend meta">
        <span><CircleCheck size={12} /> Online</span>
        <span><CircleMinus size={12} /> Offline</span>
        <span><Wifi size={12} /> {tr("Wi-Fi según el router")}</span>
        <span><Cable size={12} /> {tr("cable según el router")}</span>
        <span><Cloud size={12} /> {tr("también en el tailnet")}</span>
        <span><Container size={12} /> container</span>
        <span><Boxes size={12} /> {tr("proyecto de compose (·N containers, click para verlos)")}</span>
        <span>{tr("Las líneas muestran por dónde se conecta cada cosa, no el tráfico; la punteada, que Tailscale va por internet.")}</span>
      </div>
    {/if}
  </section>
{/if}

<style>
  .mapwrap {
    --cell: 120px;
    container-type: inline-size;
    overflow-x: auto;
    padding: 14px;
    min-width: 0;
  }
  /* Angosto (celular): celdas más chicas y menos relleno, para que entren dos por renglón. */
  @container (max-width: 520px) {
    .map {
      --cell: 100px;
    }
    .lan {
      padding: 6px;
    }
    .card {
      padding: 6px;
    }
  }
  .map {
    display: flex;
    flex-direction: column;
    align-items: center;
    min-width: calc(var(--cell) + 44px);
  }
  /* Arriba: internet al centro y Tailscale a la derecha, unidos por una línea punteada. */
  .toprow {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    align-items: start;
    width: 100%;
  }
  .side {
    display: flex;
    align-items: flex-start;
    min-width: 0;
  }
  .dash {
    flex: 0 1 48px;
    min-width: 10px;
    margin-top: 22px;
    border-top: 1px dashed var(--text-3);
  }
  .node.cloud {
    flex: 0 1 var(--cell);
    min-width: 0;
  }
  .vline {
    width: 1px;
    height: 16px;
    flex: none;
    background: var(--text-3);
  }
  .lan {
    width: 100%;
    min-width: 0;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    padding: 8px 10px 10px;
  }
  .lan.ts {
    margin-top: 12px;
    border-style: dashed;
    border-color: var(--line-strong);
  }
  .lanhead,
  .head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    margin-bottom: 6px;
    color: var(--text-2);
  }
  .lanhead :global(svg) {
    align-self: center;
    flex: none;
  }
  .ttl {
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    min-width: 0;
  }
  .head .meta,
  .lanhead .meta {
    flex: none;
    font-size: 11.5px;
  }
  .cards {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
  }
  .card {
    /* Tan ancha como sus equipos, sin pasar del recuadro; se estira para llenar la fila. */
    flex: 1 1 max(calc(var(--n, 1) * var(--cell) + 22px), 220px);
    min-width: min(100%, calc(var(--cell) + 22px));
    max-width: 100%;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    background: var(--surface-1);
    padding: 7px 10px 8px;
  }
  .card.srv {
    flex-basis: 100%;
    background: color-mix(in srgb, var(--surface-3) 45%, var(--surface-1));
    border-color: var(--line-strong);
  }
  .nodes {
    display: flex;
    flex-wrap: wrap;
    column-gap: 4px;
  }
  .srvbody {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 6px 12px;
  }
  .srvbody > .nodes {
    flex: none;
  }
  .chips {
    flex: 1 1 260px;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-content: flex-start;
    gap: 6px;
  }
  .proj {
    flex-basis: 100%;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 4px 6px;
    padding: 4px;
    border: 1px dashed var(--line-strong);
    border-radius: var(--radius-sm);
  }
  /* Ancho de celda, o más si el nombre no entra (hasta 1,8 celdas): así "TP-Link Router
     Archer AX12" se lee entero y los nombres cortos siguen alineados en la grilla. */
  .node {
    position: relative;
    width: max-content;
    min-width: var(--cell);
    max-width: calc(var(--cell) * 1.8);
    height: 80px;
    flex: none;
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
  .node.static {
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
    border-radius: var(--radius-sm);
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
  .st,
  .lk,
  .tsb {
    position: absolute;
    display: grid;
    place-items: center;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    background: var(--surface-1);
  }
  .st {
    right: -5px;
    bottom: -5px;
    color: var(--off);
  }
  .st.on {
    color: var(--ok);
  }
  .lk,
  .tsb {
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
  /* Un solo renglón: los nombres con guión ("DESKTOP-XXXX") no se parten. El completo, en el title. */
  .nm {
    max-width: 100%;
    margin-top: 3px;
    font-size: 12px;
    font-weight: 550;
    line-height: 1.3;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .off .nm {
    color: var(--text-2);
    font-weight: 450;
  }
  .ip {
    max-width: 100%;
    font-family: var(--mono);
    font-size: 10.5px;
    color: var(--text-3);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .cnt {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 24px;
    max-width: min(100%, 220px);
    min-width: 0;
    padding: 0 8px;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    background: var(--surface-1);
    font: inherit;
    font-size: 11.5px;
    color: var(--text-2);
  }
  .cnt :global(svg) {
    flex: none;
    color: var(--text-3);
  }
  button.cnt {
    cursor: pointer;
  }
  button.cnt:hover {
    background: var(--hover);
    border-color: var(--line-strong);
    color: var(--text);
  }
  .cnt .n {
    flex: none;
    color: var(--text-3);
  }
  .legend {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 16px;
    margin-top: 12px;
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
