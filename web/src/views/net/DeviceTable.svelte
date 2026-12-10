<script lang="ts">
  // Tabla de equipos: filtros (texto, tipo, estado, fuente), agrupada por tipo u ordenada por
  // columna. Click en la fila abre el detalle; el lápiz, la edición de nombre y tipo.
  import { Search, Pencil, ArrowUp, ArrowDown, Cloud } from "@lucide/svelte";
  import Select from "../../components/Select.svelte";
  import Seg from "../../components/Seg.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import Empty from "../../components/Empty.svelte";
  import { tick } from "../../lib/now.svelte";
  import { num } from "../../lib/format";
  import { KINDS, kindIcon, kindLabel, sourceLabel, fold, ipKey, seenText, NEVER_SEEN } from "../../lib/net";
  import type { NetDevice, NetKind } from "../../lib/types";

  let { devices, loading, onopen, onedit }: { devices: NetDevice[]; loading: boolean; onopen: (id: string) => void; onedit: (d: NetDevice) => void } = $props();

  let q = $state("");
  let kind = $state("");
  let onl = $state<"all" | "on" | "off">("all");
  let source = $state("");
  let group = $state<"kind" | "none">("kind");
  type Col = "name" | "ip" | "vendor" | "last";
  let sort = $state<{ col: Col; asc: boolean }>({ col: "name", asc: true });

  const kindOptions = $derived([
    { value: "", label: "Todos los tipos" },
    ...KINDS.filter((k) => devices.some((d) => d.kind === k)).map((k) => ({ value: k as string, label: kindLabel(k), hint: String(devices.filter((d) => d.kind === k).length) })),
  ]);
  const sourceOptions = $derived([
    { value: "", label: "Todas las fuentes" },
    ...[...new Set(devices.flatMap((d) => d.sources ?? []))].sort().map((s) => ({ value: s as string, label: sourceLabel(s), hint: String(devices.filter((d) => d.sources?.includes(s)).length) })),
  ]);

  const filtered = $derived.by(() => {
    const n = fold(q.trim());
    return devices.filter((d) => {
      if (kind && d.kind !== kind) return false;
      if (onl === "on" && !d.online) return false;
      if (onl === "off" && d.online) return false;
      if (source && !d.sources?.includes(source as never)) return false;
      if (n && !fold(`${d.name} ${d.auto_name} ${d.ip ?? ""} ${(d.ips ?? []).join(" ")} ${(d.macs ?? [d.mac ?? ""]).join(" ")} ${d.vendor ?? ""} ${d.hostname ?? ""}`).includes(n)) return false;
      return true;
    });
  });

  function cmp(a: NetDevice, b: NetDevice): number {
    let r = 0;
    switch (sort.col) {
      case "name":
        r = a.name.localeCompare(b.name, "es", { numeric: true });
        break;
      case "ip":
        r = ipKey(a.ip).localeCompare(ipKey(b.ip));
        break;
      case "vendor":
        r = (a.vendor || "~").localeCompare(b.vendor || "~", "es");
        break;
      case "last":
        r = Number(b.online) - Number(a.online) || b.last_seen - a.last_seen;
        break;
    }
    return sort.asc ? r : -r;
  }

  const groups = $derived.by(() => {
    const rows = [...filtered].sort(cmp);
    if (group === "none") return [{ kind: "" as NetKind | "", rows }];
    return KINDS.map((k) => ({ kind: k as NetKind | "", rows: rows.filter((d) => d.kind === k) })).filter((g) => g.rows.length);
  });

  function setSort(col: Col) {
    sort = sort.col === col ? { col, asc: !sort.asc } : { col, asc: col !== "last" };
  }
  const ariaSort = (col: Col) => (sort.col === col ? (sort.asc ? "ascending" : "descending") : undefined);
</script>

<div class="filters">
  <label class="inbox search">
    <Search size={14} />
    <input placeholder="Buscar nombre, IP, MAC o fabricante" bind:value={q} aria-label="Buscar equipos" />
  </label>
  <div class="sel"><Select bind:value={kind} options={kindOptions} label="Filtrar por tipo" compact /></div>
  <div class="sel"><Select bind:value={source} options={sourceOptions} label="Filtrar por fuente" compact /></div>
  <Seg bind:value={onl} label="Estado" options={[{ value: "all", label: "Todos" }, { value: "on", label: "Online" }, { value: "off", label: "Offline" }]} />
  <span class="grow"></span>
  <Seg bind:value={group} label="Agrupar" options={[{ value: "kind", label: "Por tipo" }, { value: "none", label: "Sin agrupar" }]} />
</div>

<section class="panel">
  {#if loading}
    <div class="pad">{#each Array(8) as _, i (i)}<span class="skeleton" style="height: 22px; margin: 6px 0"></span>{/each}</div>
  {:else if !filtered.length}
    <Empty title="Nada para mostrar" text={devices.length ? "Ningún equipo coincide con los filtros." : "Todavía no hay equipos."} />
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            <th aria-sort={ariaSort("name")}><button class="sort" onclick={() => setSort("name")}>Device {#if sort.col === "name"}{#if sort.asc}<ArrowUp size={11} />{:else}<ArrowDown size={11} />{/if}{/if}</button></th>
            <th>Estado</th>
            <th>Tipo</th>
            <th aria-sort={ariaSort("vendor")}><button class="sort" onclick={() => setSort("vendor")}>Fabricante {#if sort.col === "vendor"}{#if sort.asc}<ArrowUp size={11} />{:else}<ArrowDown size={11} />{/if}{/if}</button></th>
            <th aria-sort={ariaSort("ip")}><button class="sort" onclick={() => setSort("ip")}>IP {#if sort.col === "ip"}{#if sort.asc}<ArrowUp size={11} />{:else}<ArrowDown size={11} />{/if}{/if}</button></th>
            <th>MAC</th>
            <th aria-sort={ariaSort("last")}><button class="sort" onclick={() => setSort("last")}>Última vez {#if sort.col === "last"}{#if sort.asc}<ArrowUp size={11} />{:else}<ArrowDown size={11} />{/if}{/if}</button></th>
            <th>Fuentes</th>
            <th><span class="sr-only">Editar</span></th>
          </tr>
        </thead>
        <tbody>
          {#each groups as g (g.kind)}
            {#if g.kind}
              {@const GI = kindIcon(g.kind)}
              <tr class="grp"><td colspan="9"><GI size={13} /> {kindLabel(g.kind)} <span class="meta num">{g.rows.filter((d) => d.online).length} de {g.rows.length} online</span></td></tr>
            {/if}
            {#each g.rows as d (d.id)}
              {@const Icon = kindIcon(d.kind)}
              <tr class="row" class:off={!d.online} onclick={() => onopen(d.id)}>
                <td>
                  <div class="namecell">
                  <button class="name" onclick={(e) => { e.stopPropagation(); onopen(d.id); }} title={d.hostname ? `Nombre en la red: ${d.hostname}` : undefined}>
                    <span class="ic"><Icon size={15} /></span>
                    <span class="ellipsis">{d.name}</span>
                    {#if d.tailscale && d.net === "lan"}<span class="ts" title="También está en el tailnet"><Cloud size={12} /></span>{/if}
                  </button>
                  {#if d.override}<span class="chip" title="Nombre o tipo puestos a mano">editado</span>{/if}
                  </div>
                </td>
                <td><StateBadge tone={d.online ? "ok" : "off"} label={d.online ? "Online" : "Offline"} /></td>
                <td class="kind" title={d.override?.kind ? `Puesto a mano. Automático: ${kindLabel(d.auto_kind)}` : d.kind_why}>{kindLabel(d.kind)}</td>
                <td class="ellipsis vendor">{d.vendor ?? ""}</td>
                <td class="mono">{d.ip ?? ""}{#if (d.ips?.length ?? 0) > 1}<span class="meta" title={d.ips.join("\n")}> +{d.ips.length - 1}</span>{/if}</td>
                <td class="mono mac">{d.mac ?? ""}{#if (d.macs?.length ?? 0) > 1}<span class="meta" title={`Otras interfaces del mismo equipo:\n${d.macs.slice(1).join("\n")}`}> +{d.macs.length - 1}</span>{/if}{#if d.random_mac}<span class="chip" title="MAC privada (aleatoria): los celulares la cambian cada tanto, así que el fabricante no se sabe y puede aparecer como equipo nuevo.">privada</span>{/if}</td>
                <td class="meta num" title={d.last_seen ? undefined : NEVER_SEEN}>{d.online ? "ahora" : seenText(d.last_seen, tick.now)}</td>
                <td class="srcs meta" title={(d.sources ?? []).map(sourceLabel).join("\n")}>{(d.sources ?? []).length}</td>
                <td class="edit">
                  <button class="icon-btn" title="Editar nombre y tipo" onclick={(e) => { e.stopPropagation(); onedit(d); }}><Pencil size={13} /></button>
                </td>
              </tr>
            {/each}
          {/each}
        </tbody>
      </table>
    </div>
    <p class="foot meta">{num(filtered.length)} de {num(devices.length)} equipos. El tráfico de cada equipo no se ve: los equipos de la LAN hablan con internet por el router, no por el server.</p>
  {/if}
</section>

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
  }
  .search {
    width: 280px;
    height: 30px;
  }
  .sel {
    width: 180px;
  }
  .grow {
    flex: 1;
  }
  .pad {
    padding: 10px 14px;
  }
  /* El botón de ordenar tiene que verse como el resto de los encabezados (mayúsculas,
     espaciado): el navegador le pone text-transform: none a los botones. */
  .sort {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 0;
    background: none;
    border: 0;
    font: inherit;
    color: inherit;
    text-transform: inherit;
    letter-spacing: inherit;
    cursor: pointer;
  }
  .sort:hover {
    color: var(--text);
  }
  .grp td {
    background: var(--surface-1);
    color: var(--text-2);
    font-size: 12px;
    font-weight: 600;
    padding-top: 10px;
  }
  .grp :global(svg) {
    vertical-align: -2px;
    margin-right: 4px;
  }
  .grp .meta {
    font-weight: 400;
    margin-left: 6px;
  }
  .row {
    cursor: pointer;
  }
  .namecell {
    display: flex;
    align-items: center;
    gap: 6px;
    max-width: 280px;
  }
  .name {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    padding: 0;
    background: none;
    border: 0;
    font: inherit;
    font-weight: 550;
    color: var(--text);
    cursor: pointer;
    text-align: left;
  }
  .name:hover .ellipsis {
    text-decoration: underline;
  }
  .ic {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    flex: none;
    border-radius: 7px;
    background: var(--surface-3);
    color: var(--text-2);
  }
  .ts {
    display: inline-grid;
    color: var(--text-3);
  }
  .off .name,
  .off .kind,
  .off .vendor,
  .off .mono {
    color: var(--text-2);
  }
  .off .ic {
    color: var(--text-3);
  }
  .vendor {
    max-width: 200px;
    color: var(--text-2);
  }
  .mono {
    font-family: var(--mono);
    font-size: 12.5px;
  }
  .mac .chip {
    margin-left: 6px;
    font-family: var(--font);
  }
  .srcs {
    text-align: center;
  }
  .edit {
    width: 36px;
    text-align: right;
  }
  .edit .icon-btn {
    opacity: 0.55;
  }
  .row:hover .edit .icon-btn,
  .edit .icon-btn:focus-visible {
    opacity: 1;
  }
  .foot {
    margin: 0;
    padding: 8px 14px;
    border-top: 1px solid var(--line);
    font-size: 12px;
  }
  @media (max-width: 760px) {
    .search,
    .sel {
      width: 100%;
    }
  }
</style>
