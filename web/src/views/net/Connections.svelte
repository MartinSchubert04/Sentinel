<script lang="ts">
  // Conexiones vivas del server (nf_conntrack), por net.conns cada 3 s: solo mientras esta
  // pestaña está abierta, el server lee la tabla. Arriba el diagrama de flujo (quién abrió la
  // conexión → con quién, grosor por velocidad, bytes o cantidad) y abajo la tabla.
  import { Search, Info } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import FlowChart from "./FlowChart.svelte";
  import { get } from "../../lib/api";
  import { subscribe } from "../../lib/stream.svelte";
  import { bytesText, rateText, num } from "../../lib/format";
  import { endpointIcon, endpointName, ENDPOINT_KIND, fold } from "../../lib/net";
  import type { NetConn, NetConnSnapshot, NetDevice, NetEndpoint } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { devices, onopen }: { devices: Map<string, NetDevice>; onopen: (id: string) => void } = $props();

  let snap = $state<NetConnSnapshot | null>(null);
  let error = $state("");
  $effect(() => {
    let first = true;
    get<NetConnSnapshot>("/api/net/connections").then(
      (s) => first && !snap && (snap = s),
      (e) => (error = String(e?.message ?? e)),
    );
    const off = subscribe<NetConnSnapshot>("net.conns", (s) => {
      first = false;
      snap = s;
      error = "";
    });
    return off;
  });

  let q = $state("");
  let proto = $state("");
  const name = (e: NetEndpoint) => (e.kind === "device" && e.device_id ? (devices.get(e.device_id)?.name ?? endpointName(e)) : endpointName(e));
  const conns = $derived.by(() => {
    const n = fold(q.trim());
    return (snap?.conns ?? []).filter((c) => {
      if (proto && c.proto !== proto) return false;
      if (n && !fold(`${name(c.src)} ${c.src.ip} ${name(c.dst)} ${c.dst.ip} ${c.dst.port ?? ""} ${c.proto} ${c.state ?? ""}`).includes(n)) return false;
      return true;
    });
  });
  const protos = $derived(Object.entries(snap?.by_proto ?? {}).sort((a, b) => b[1] - a[1]));
  const hasRate = $derived(!!snap?.flows.some((f) => f.rate != null));
  const measure = $derived<"rate" | "bytes" | "conns">(!snap?.acct ? "conns" : hasRate ? "rate" : "bytes");
  const total = (c: NetConn) => c.bytes_out + c.bytes_in;
  const STATE: Record<string, string> = {
    ESTABLISHED: tr("Establecida"),
    TIME_WAIT: tr("Cerrándose"),
    CLOSE_WAIT: tr("Cerrándose"),
    FIN_WAIT: tr("Cerrándose"),
    LAST_ACK: tr("Cerrándose"),
    CLOSE: tr("Cerrada"),
    SYN_SENT: tr("Abriendo"),
    SYN_RECV: tr("Abriendo"),
  };
  const stateText = (c: NetConn) => (c.unreplied ? tr("Sin respuesta") : c.state ? (STATE[c.state] ?? c.state) : c.assured ? tr("Activa") : "");
</script>

<p class="notice meta">
  <Info size={13} />
  <span>{tr("Acá está solo lo que entra, sale o pasa por el server. El tráfico de cada equipo de la LAN no se ve sin el router: los equipos salen a internet por el router, no por el server. El total de la interfaz del server está en Hosts → server.")}</span>
</p>

{#if error && !snap}
  <Banner text={tr("No se pudieron leer las conexiones: {0}", error)} />
{:else if !snap}
  <div class="panel"><span class="skeleton" style="height: 260px"></span></div>
{:else if !snap.available}
  <Banner text={snap.error || tr("No se puede leer la tabla de conexiones del server.")} />
{:else}
  <section class="panel flow">
    <div class="panel-head">
      <h2>{tr("Flujo de conexiones")}</h2>
      <span class="sub">
        {#if measure === "rate"}{tr("grosor por velocidad (bytes/s en los dos sentidos)")}{:else if measure === "bytes"}{tr("grosor por bytes; la velocidad aparece en la próxima lectura")}{:else}{tr("grosor por cantidad de conexiones: el kernel no cuenta bytes (nf_conntrack_acct=0)")}{/if}
      </span>
    </div>
    {#if snap.flows.length}
      <FlowChart flows={snap.flows} {measure} {name} {devices} {onopen} />
    {:else}
      <Empty title={tr("No hay conexiones")} text={tr("La tabla del kernel está vacía.")} />
    {/if}
  </section>

  <section class="panel">
    <div class="panel-head">
      <h2>{tr("Conexiones")}</h2>
      <span class="sub num">{tr("{0} en la tabla{1}{2}", num(snap.total), snap.max ? tr(" (tope {0})", num(snap.max)) : "", snap.conns.length < snap.total ? tr("; se muestran las {0} con más tráfico", num(snap.conns.length)) : "")}</span>
      <span class="grow"></span>
      <label class="inbox search">
        <Search size={14} />
        <input placeholder={tr("Buscar")} bind:value={q} aria-label={tr("Buscar conexiones")} />
      </label>
      <div class="protos" role="group" aria-label={tr("Protocolo")}>
        <button class="chip-btn" aria-pressed={!proto} onclick={() => (proto = "")}>{tr("Todas")}</button>
        {#each protos as [p, n] (p)}
          <button class="chip-btn" aria-pressed={proto === p} onclick={() => (proto = proto === p ? "" : p)}>{p} <span class="meta num">{num(n)}</span></button>
        {/each}
      </div>
    </div>
    {#if !conns.length}
      <Empty title={tr("Nada para mostrar")} text={tr("Ninguna conexión coincide con el filtro.")} />
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th>Proto</th>
              <th>{tr("Origen")}</th>
              <th>{tr("Destino")}</th>
              <th class="r">Port</th>
              <th>{tr("Estado")}</th>
              {#if snap.acct}<th class="r">{tr("Tráfico")}</th><th class="r">{tr("Ahora")}</th>{/if}
            </tr>
          </thead>
          <tbody>
            {#each conns as c, i (i)}
              <tr>
                <td class="mono">{c.proto}</td>
                {#each [c.src, c.dst] as e, j (j)}
                  {@const Icon = endpointIcon(e, devices)}
                  <td>
                    <span class="ep" title="{ENDPOINT_KIND[e.kind] ?? e.kind}{e.ip ? ` · ${e.ip}` : ''}{e.port && j === 0 ? `:${e.port}` : ''}{e.name_from === 'adguard' ? tr(" · nombre según AdGuard") : e.name_from === 'dns' ? tr(" · nombre por DNS inverso") : ''}">
                      <Icon size={13} />
                      {#if e.kind === "device" && e.device_id}
                        <button class="link ellipsis" onclick={() => onopen(e.device_id!)}>{name(e)}</button>
                      {:else}
                        <span class="ellipsis" class:mono={!e.name}>{name(e)}</span>
                      {/if}
                      {#if j === 1 && c.nat}<span class="chip" title={tr("La respuesta viene de otra dirección: un puerto publicado de Docker que atiende un container, o un container que sale a internet.")}>NAT</span>{/if}
                    </span>
                  </td>
                {/each}
                <td class="r mono">{c.dst.port || ""}</td>
                <td class="meta">{stateText(c)}</td>
                {#if snap.acct}
                  <td class="r num" title={tr("Enviado {0} · recibido {1}", bytesText(c.bytes_out), bytesText(c.bytes_in))}>{bytesText(total(c))}</td>
                  <td class="r num">{c.rate == null ? "—" : rateText(c.rate)}</td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>
{/if}

<style>
  .notice {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    margin: 0 0 12px;
    font-size: 12.5px;
  }
  .notice :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .flow {
    margin-bottom: 12px;
  }
  .panel-head {
    flex-wrap: wrap;
    gap: 8px 12px;
  }
  .grow {
    flex: 1;
  }
  .search {
    width: 200px;
    height: 28px;
  }
  .protos {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
  }
  .chip-btn {
    height: 26px;
    padding: 0 9px;
    border: 1px solid var(--line);
    border-radius: 999px;
    background: none;
    color: var(--text-2);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
  }
  .chip-btn:hover {
    border-color: var(--line-strong);
    color: var(--text);
  }
  .chip-btn[aria-pressed="true"] {
    background: var(--sel);
    border-color: var(--accent);
    color: var(--text);
  }
  .ep {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 280px;
    min-width: 0;
    color: var(--text-2);
  }
  .ep .ellipsis {
    color: var(--text);
  }
  .ep .chip {
    font-size: 10.5px;
  }
  .mono {
    font-family: var(--mono);
    font-size: 12.5px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
    color: var(--text);
    cursor: pointer;
    text-align: left;
  }
  .link:hover {
    text-decoration: underline;
  }
  @media (max-width: 760px) {
    .search {
      width: 100%;
    }
  }
</style>
