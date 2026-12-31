<script lang="ts">
  // Hosts: una tarjeta por host con lo básico en vivo, y abajo las placas en su propia sección.
  // La tarjeta lleva al detalle.
  import { Server, Thermometer, Cpu, MemoryStick, Zap, Download, LoaderCircle, Wifi, Timer } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import StateBadge from "../components/StateBadge.svelte";
  import Sparkline from "../components/Sparkline.svelte";
  import Meter from "../components/Meter.svelte";
  import { get, errText } from "../lib/api";
  import { agentVer, canUpdate, requestUpdate, vtag } from "../lib/agentupdate";
  import { ask } from "../lib/confirm.svelte";
  import { toast } from "../lib/toast.svelte";
  import { resource } from "../lib/resource.svelte";
  import { hostsLive, seedHosts, watchHosts } from "../lib/live.svelte";
  import { tick } from "../lib/now.svelte";
  import { href } from "../lib/router.svelte";
  import { pctText, join, temp, watts, duration, num } from "../lib/format";
  import { hostStatus, wifiLabel, OS_LABEL } from "../lib/status";
  import type { HostHistory, HostSummary } from "../lib/types";
  import { tr } from "../lib/i18n";

  const hosts = resource(() => get<HostSummary[]>("/api/hosts"), { every: 60_000 });
  let hist = $state<Record<string, (number | null)[]>>({});

  $effect(() => {
    const list = hosts.data;
    if (!list) return;
    seedHosts(list);
    return watchHosts(list.map((h) => h.id));
  });

  // Historia de 24 h para las sparklines (una vez por host): CPU, o RAM si es una placa.
  $effect(() => {
    for (const h of hosts.data ?? []) {
      if (hist[h.id]) continue;
      hist[h.id] = [];
      get<HostHistory>(`/api/hosts/${encodeURIComponent(h.id)}/history?range=24h`)
        .then((r) => {
          hist[h.id] = r.points.map((p) => (h.kind !== "device" ? p.cpu : p.ram_used != null && p.ram_total ? (p.ram_used / p.ram_total) * 100 : null));
        })
        .catch(() => {});
    }
  });

  const cards = $derived(
    (hosts.data ?? [])
      .map((h) => hostsLive[h.id] ?? { host: h, ts: 0, cpu: [] })
      .sort((a, b) => Number(b.host.online) - Number(a.host.online) || (a.host.kind === "server" ? -1 : 1)),
  );

  const machines = $derived(cards.filter((c) => c.host.kind !== "device"));
  const boards = $derived(cards.filter((c) => c.host.kind === "device"));

  // Agentes atrasados que se pueden actualizar desde acá.
  const outdated = $derived(cards.map((c) => c.host).filter(canUpdate));
  let updatingAll = $state(false);
  async function updateAll() {
    const list = outdated;
    const latest = list[0]?.latest ?? "";
    if (!(await ask({ title: tr("¿Actualizar {0} agentes a {1}?", list.length, vtag(latest)), body: tr("{0}. Cada uno baja la versión del release de GitHub, verifica el SHA-256 y se reinicia solo.", list.map((h) => h.name).join(", ")), confirm: "Update all" }))) return;
    updatingAll = true;
    const failed: string[] = [];
    for (const h of list) {
      try {
        await requestUpdate(h);
      } catch (e) {
        failed.push(`${h.name}: ${errText(e)}`);
      }
    }
    updatingAll = false;
    if (failed.length) toast(tr("No se pudo pedir el update a {0}", failed.join("; ")), "crit", 8000);
    else toast(tr("Update pedido a {0} agentes", list.length), "info");
  }
</script>

<PageHeader title="Hosts" sub={tr("El server, los hosts con el agente instalado y las placas.")}>
  {#if outdated.length > 1}
    <button class="btn sm" onclick={updateAll} disabled={updatingAll} title={tr("Pide el update a la última versión a los {0} agentes atrasados que se pueden actualizar desde acá.", outdated.length)}>
      <Download size={13} /> {updatingAll ? tr("Pidiendo…") : `Update all (${outdated.length})`}
    </button>
  {/if}
</PageHeader>

{#if hosts.loading}
  <div class="grid">
    {#each [1, 2, 3] as i (i)}<div class="panel card"><span class="skeleton" style="height: 150px"></span></div>{/each}
  </div>
{:else if hosts.error && !hosts.data}
  <Banner text={tr("No se pudo cargar la lista de hosts: {0}", hosts.error)} retry={hosts.reload} />
{:else if !cards.length}
  <div class="panel">
    <Empty icon={Server} title={tr("No hay hosts")} text={tr("El server se mide solo. Para sumar otra PC o el hub, dalo de alta en Settings y corré el comando de instalación del agente.")} action={tr("Agregar un host")} href={href("settings", "hosts")} />
  </div>
{:else}
  {@render grid(machines)}
  {#if boards.length}
    <section class="boards" aria-labelledby="boards-title">
      <h2 id="boards-title">{tr("Placas")} <span class="meta">{tr("{0} de {1} online", boards.filter((c) => c.host.online).length, boards.length)}</span></h2>
      {@render grid(boards)}
    </section>
  {/if}
{/if}

{#snippet grid(list: typeof cards)}
  <div class="grid">
    {#each list as s (s.host.id)}
      {@const h = s.host}
      {@const st = hostStatus(h, tick.now)}
      {@const av = agentVer(h)}
      <a class="panel card" class:off={!h.online} href={href("hosts", h.id)}>
        <div class="top">
          <div class="id">
            <span class="name ellipsis">{h.name}</span>
            <span class="meta mono">
              {h.kind === "device" ? h.arch : `${OS_LABEL[h.os] ?? h.os} · ${h.arch}`}{h.kind === "server" ? " · server" : ""}
              {#if h.kind === "device"}
                {#if h.update?.state === "updating"}
                  <span class="chip info upd" title={tr("Instalando {0}", h.update.version)}><LoaderCircle size={11} /> Updating</span>
                {:else if h.update?.state === "failed"}
                  <span class="chip crit upd" title={tr("No se instaló {0}: {1}", h.update.version, h.update.error ?? tr("sin motivo"))}>Failed</span>
                {/if}
              {:else if av.kind === "updating"}
                <span class="chip info upd" title={tr("Actualizando el agente a {0}", vtag(av.latest))}><LoaderCircle size={11} /> Updating</span>
              {:else if av.kind === "failed"}
                <span class="chip crit upd" title={tr("Falló el update a {0}: {1}", vtag(av.latest), av.error ?? tr("sin motivo"))}>Failed</span>
              {:else if ["behind", "manual", "offline"].includes(av.kind)}
                <span class="chip warn upd" title={tr("Agente {0}; la última es {1}{2}.", vtag(av.version), vtag(av.latest), av.kind === 'manual' ? tr(". Necesita un update manual una vez (ver el detalle del host)") : '')}>{vtag(av.version)} → {vtag(av.latest)}</span>
              {/if}
            </span>
          </div>
          <StateBadge tone={st.tone} label={st.label} />
        </div>
        <div class="metrics" class:stale={!h.online}>
          {#if h.kind === "device"}
            <div class="m">
              <span class="ml"><Wifi size={13} /> WiFi</span>
              <span class="mv num">{h.online && h.device ? `${num(h.device.rssi)} dBm` : "—"}</span>
              {#if h.online && h.device}<span class="meta">{wifiLabel(h.device.rssi)}</span>{/if}
            </div>
          {:else}
            <div class="m">
              <span class="ml"><Cpu size={13} /> CPU</span>
              <span class="mv num">{h.online ? pctText(h.cpu) : "—"}</span>
              <Meter value={h.online ? h.cpu : null} label={tr("CPU de {0}", h.name)} height={4} />
            </div>
          {/if}
          <div class="m">
            <span class="ml"><MemoryStick size={13} /> RAM</span>
            <span class="mv num">{h.online ? pctText(h.ram) : "—"}</span>
            <Meter value={h.online ? h.ram : null} label={tr("RAM de {0}", h.name)} height={4} />
          </div>
          <div class="m">
            <span class="ml"><Thermometer size={13} /> Temp</span>
            <span class="mv num">{h.online ? join(temp(h.temp ?? h.metrics?.gpu?.temp_c)) : "—"}</span>
            {#if h.online && h.metrics?.gpu}<span class="meta num">{h.temp != null ? `GPU ${join(temp(h.metrics.gpu.temp_c))}` : tr("de la GPU")}</span>{/if}
          </div>
          <div class="m">
            {#if h.kind === "device"}
              <span class="ml"><Timer size={13} /> Uptime</span>
              <span class="mv num">{h.online ? duration(h.metrics.uptime) : "—"}</span>
            {:else}
              <span class="ml"><Zap size={13} /> {tr("Potencia")}</span>
              <span class="mv num">{h.online ? join(watts(h.power_w)) : "—"}</span>
            {/if}
          </div>
        </div>
        <div class="spark">
          <span class="meta">{h.kind === "device" ? "RAM" : "CPU"}, 24 h</span>
          <Sparkline values={[...(hist[h.id] ?? []), !h.online ? null : h.kind === "device" ? h.ram : h.cpu]} min={0} max={100} label={h.kind === "device" ? tr("RAM de {0} en las últimas 24 horas", h.name) : tr("CPU de {0} en las últimas 24 horas", h.name)} />
        </div>
      </a>
    {/each}
  </div>
{/snippet}

<style>
  .boards {
    margin-top: 28px;
  }
  h2 {
    margin-bottom: 10px;
    font-size: 15px;
    font-weight: 600;
  }
  h2 .meta {
    margin-left: 6px;
    font-weight: 400;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(290px, 100%), 1fr));
    gap: 12px;
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px;
    color: var(--text);
    text-decoration: none;
    transition: border-color 0.12s;
  }
  .card:hover {
    border-color: var(--control);
    text-decoration: none;
  }
  .top {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
  }
  .id {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .upd {
    height: 16px;
    margin-left: 4px;
    padding: 0 4px;
    font-size: 10.5px;
    vertical-align: 1px;
  }
  .name {
    font-size: 15px;
    font-weight: 600;
  }
  .metrics {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px 16px;
  }
  .m {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .ml {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: var(--text-2);
  }
  .mv {
    font-size: 18px;
  }
  .spark {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin-top: auto;
  }
</style>
