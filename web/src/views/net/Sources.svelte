<script lang="ts">
  // De dónde sale el inventario: cada fuente con su estado, cuántos equipos aportó y qué
  // falta. Plegado muestra solo los chips; desplegado, el detalle y los links a Settings.
  import { ChevronDown, ChevronRight } from "@lucide/svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { href } from "../../lib/router.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, duration, num } from "../../lib/format";
  import type { NetSourceInfo, NetStatus } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { status }: { status: NetStatus } = $props();
  let open = $state(false);

  const where: Record<string, { label: string; tab: string } | undefined> = {
    ha: { label: tr("Settings → Hogar"), tab: "home" },
    adguard: { label: tr("Settings → Red"), tab: "net" },
    nmap: { label: tr("Settings → Red"), tab: "net" },
    sentinel: { label: "Settings → Hosts", tab: "hosts" },
  };

  const bad = $derived(status.sources.filter((s) => !s.ok));
  const tone = (s: NetSourceInfo) => (s.ok ? "ok" : "warn");
  const ouiText = $derived(
    status.oui.state === "ready"
      ? tr("{0} prefijos ({1})", num(status.oui.entries), status.oui.source === "ieee" ? "IEEE" : tr("lista de nmap"))
      : status.oui.state === "downloading"
        ? tr("Bajando la lista de la IEEE…")
        : status.oui.state === "error"
          ? tr("No se pudo bajar: {0}", status.oui.error ?? "error")
          : tr("Sin lista: el fabricante queda vacío"),
  );
  const scanText = $derived.by(() => {
    const s = status.scan;
    if (!s.available) return tr("nmap no está instalado en el server");
    if (!s.enabled) return tr("Apagado en Settings → Red");
    if (s.running) return tr("Escaneando ahora…");
    const parts = [tr("cada {0}", duration(s.every))];
    if (s.last_at) parts.push(tr("el último {0}: {1} equipos{2}", ago(s.last_at, tick.now), num(s.last_found), s.last_took_ms ? tr(" en {0} s", num(s.last_took_ms / 1000, 1)) : ""));
    if (s.error) parts.push(s.error);
    return parts.join(" · ");
  });
</script>

<section class="panel src">
  <button class="head" aria-expanded={open} onclick={() => (open = !open)}>
    {#if open}<ChevronDown size={14} />{:else}<ChevronRight size={14} />{/if}
    <span class="title">{tr("Fuentes")}</span>
    <span class="chips">
      {#each status.sources as s (s.id)}
        <span class="chip" class:warn={!s.ok} title={s.detail || s.label}><span class="lbl">{s.label}</span>{#if s.ok && s.id !== "conntrack"}<span class="n num">{num(s.count)}</span>{/if}</span>
      {/each}
    </span>
    {#if bad.length}<span class="meta">{tr("{0} sin datos", bad.length)}</span>{/if}
  </button>
  {#if open}
    <ul class="list">
      {#each status.sources as s (s.id)}
        {@const w = where[s.id]}
        <li>
          <StateBadge tone={tone(s)} label={s.ok ? tr("Anda") : tr("Sin datos")} />
          <span class="name">{s.label}</span>
          <span class="meta">
            {#if s.ok && s.id !== "conntrack"}{num(s.count)} {s.count === 1 ? tr("equipo") : tr("equipos")}{s.last_at ? ` · ${ago(s.last_at, tick.now)}` : ""}{/if}
            {#if s.detail}{s.ok && s.id !== "conntrack" ? " · " : ""}{s.detail}{/if}
            {#if !s.ok && w}· <a href={href("settings", w.tab)}>{w.label}</a>{/if}
          </span>
        </li>
      {/each}
      <li>
        <StateBadge tone={status.scan.available && status.scan.enabled && !status.scan.error ? "ok" : status.scan.available ? "off" : "warn"} label={status.scan.available ? (status.scan.enabled ? tr("Prendido") : tr("Apagado")) : tr("Falta nmap")} />
        <span class="name">{tr("Escaneo periódico")}</span>
        <span class="meta">{scanText}</span>
      </li>
      <li>
        <StateBadge tone={status.oui.state === "ready" ? "ok" : status.oui.state === "downloading" ? "info" : "warn"} label={status.oui.state === "ready" ? tr("Lista") : status.oui.state === "downloading" ? tr("Bajando") : tr("Falta")} />
        <span class="name">{tr("Fabricantes (OUI)")}</span>
        <span class="meta">{ouiText}</span>
      </li>
      <li>
        <StateBadge tone={status.root ? "ok" : "warn"} label={status.root ? "Root" : tr("Sin root")} />
        <span class="name">{tr("Permisos")}</span>
        <span class="meta">{status.root ? tr("Sentinel corre como root: puede leer conntrack y escanear con nmap.") : tr("Sin root no se leen las conexiones ni anda el ping por ARP de nmap.")}{status.gateway ? ` Router: ${status.gateway}.` : ""}</span>
      </li>
    </ul>
  {/if}
</section>

<style>
  .src {
    margin-bottom: 12px;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 40px;
    padding: 6px 14px;
    background: none;
    border: 0;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    border-radius: var(--radius);
  }
  .head:hover {
    background: var(--hover);
  }
  .title {
    font-weight: 600;
    font-size: 13px;
    flex: none;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
    flex: 1;
    min-width: 0;
  }
  /* En pantallas angostas un chip no pasa del ancho del panel: el nombre se corta con "…". */
  .chips .chip {
    max-width: 100%;
    min-width: 0;
  }
  .lbl {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .n {
    flex: none;
    color: var(--text-3);
    margin-left: 4px;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 2px 0 8px;
    border-top: 1px solid var(--line);
  }
  .list li {
    display: grid;
    grid-template-columns: 110px 200px minmax(0, 1fr);
    gap: 12px;
    align-items: baseline;
    padding: 5px 14px;
    font-size: 13px;
  }
  .name {
    font-weight: 550;
  }
  @media (max-width: 760px) {
    .list li {
      grid-template-columns: 1fr;
      gap: 2px;
    }
  }
</style>
