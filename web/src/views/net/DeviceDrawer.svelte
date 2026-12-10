<script lang="ts">
  // Detalle de un equipo: datos y de dónde salen, Tailscale, lo que dice el router por Home
  // Assistant, presencia de 7 días, DNS, conexiones vivas que pasan por el server y puertos
  // (escaneo a pedido). Se puede corregir nombre y tipo.
  import { Pencil, Radar, Cloud, ExternalLink } from "@lucide/svelte";
  import Drawer from "../../components/Drawer.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import Banner from "../../components/Banner.svelte";
  import TimeChart from "../../components/TimeChart.svelte";
  import EditForm from "./EditForm.svelte";
  import BarList from "./BarList.svelte";
  import QueryTable from "./QueryTable.svelte";
  import { get, post, errText } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { tick } from "../../lib/now.svelte";
  import { href } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { ago, bytesText, rateText, dayYear, hourMin, num, day } from "../../lib/format";
  import { kindIcon, kindLabel, sourceLabel, NAME_FROM, endpointName, attrText, hourly, seenText, NEVER_SEEN } from "../../lib/net";
  import type { NetDevice, NetDeviceDetail, NetEndpoint } from "../../lib/types";

  let {
    id,
    base,
    devices,
    onclose,
    onsaved,
    onopen,
  }: { id: string; base?: NetDevice; devices: Map<string, NetDevice>; onclose: () => void; onsaved: (d: NetDevice) => void; onopen: (id: string) => void } = $props();

  const det = resource(() => get<NetDeviceDetail>(`/api/net/device/${encodeURIComponent(id)}`), { every: 30_000 });
  // La lista en vivo (net.devices) manda sobre el detalle, que se pide cada 30 s.
  const d = $derived(base ?? det.data?.device);
  const x = $derived(det.data);
  let editing = $state(false);

  let scanning = $state(false);
  let scanned = $state<NetDevice | null>(null);
  const ports = $derived((scanned?.ports_at ?? 0) > (d?.ports_at ?? 0) ? scanned!.ports : (d?.ports ?? []));
  const portsAt = $derived(Math.max(scanned?.ports_at ?? 0, d?.ports_at ?? 0));
  async function scan() {
    scanning = true;
    try {
      scanned = await post<NetDevice>(`/api/net/device/${encodeURIComponent(id)}/scan`);
      onsaved(scanned);
      toast(`Escaneo terminado: ${scanned.ports.length} ${scanned.ports.length === 1 ? "puerto abierto" : "puertos abiertos"}`);
    } catch (e) {
      toast(`No se pudo escanear: ${errText(e)}`, "crit");
    } finally {
      scanning = false;
    }
  }

  // Presencia: 7 filas (días) × 24 columnas (horas), del más viejo al de hoy.
  const H = 3_600_000;
  const grid = $derived.by(() => {
    const by = new Map((x?.presence ?? []).map((p) => [p.t, p.online]));
    const today = new Date(tick.now);
    today.setHours(0, 0, 0, 0);
    const rows: { day: number; cells: { t: number; v: number | null }[] }[] = [];
    for (let i = 6; i >= 0; i--) {
      const start = today.getTime() - i * 24 * H;
      const cells = [];
      for (let h = 0; h < 24; h++) {
        const t = start + h * H;
        cells.push({ t, v: t > tick.now ? null : (by.get(t) ?? 0) });
      }
      rows.push({ day: start, cells });
    }
    return rows;
  });
  const dns = $derived(hourly(x?.dns_hours ?? [], tick.now));
  const dnsTotal = $derived((x?.dns_hours ?? []).reduce((a, h) => ({ q: a.q + h.queries, b: a.b + h.blocked }), { q: 0, b: 0 }));
  const other = (e: NetEndpoint) => (e.kind === "device" && e.device_id ? (devices.get(e.device_id)?.name ?? endpointName(e)) : endpointName(e));

  const HA_ATTR: Record<string, string> = {
    connection: "Conexión",
    connection_type: "Conexión",
    band: "Banda",
    ssid: "Red Wi-Fi",
    signal: "Señal",
    signal_strength: "Señal",
    rssi: "Señal (RSSI)",
    up_speed: "Up",
    down_speed: "Down",
    tx_rate: "Velocidad de enlace (envío)",
    rx_rate: "Velocidad de enlace (recepción)",
    online_time: "Tiempo conectado",
    traffic_usage: "Tráfico",
  };
  const VALUE: Record<string, string> = { wired: "Cable", wireless: "Wi-Fi", wifi: "Wi-Fi", ethernet: "Cable" };
</script>

<Drawer title={d?.name ?? "Device"} {onclose} width={720}>
  {#if !d}
    {#if det.error}<Banner text="No se pudo cargar el equipo: {det.error}" retry={det.reload} />{:else}<span class="skeleton" style="height: 200px"></span>{/if}
  {:else}
    {@const Icon = kindIcon(d.kind)}
    <div class="head">
      <span class="big"><Icon size={22} /></span>
      <div class="titles">
        <div class="row1">
          <StateBadge tone={d.online ? "ok" : "off"} label={d.online ? "Online" : d.last_seen ? `Offline ${ago(d.last_seen, tick.now)}` : "Offline"} />
          <span class="meta">{kindLabel(d.kind)}{d.override?.kind ? " (puesto a mano)" : ""}</span>
          {#if d.gateway}<span class="chip">puerta de enlace</span>{/if}
          {#if d.self}<span class="chip">este server</span>{/if}
        </div>
        <span class="meta why">{d.override?.kind ? `Automático: ${kindLabel(d.auto_kind)}. ` : ""}Por qué: {d.kind_why || "sin pistas"}.</span>
      </div>
      <button class="btn sm" onclick={() => (editing = !editing)} aria-expanded={editing}><Pencil size={13} /> Editar</button>
    </div>

    {#if editing}
      <section class="box">
        <EditForm device={d} onsaved={(n) => { onsaved(n); editing = false; }} oncancel={() => (editing = false)} />
      </section>
    {/if}

    <section>
      <h3 class="section-label">Datos</h3>
      <dl class="kv">
        <dt>IP</dt><dd class="mono">{d.ips.length ? d.ips.join(" · ") : "—"}</dd>
        <dt>MAC</dt><dd class="mono">{d.mac ?? "—"}{#if d.random_mac}<span class="chip" title="Bit de administración local: los celulares usan MAC privadas y la cambian cada tanto.">privada</span>{/if}</dd>
        {#if (d.macs?.length ?? 0) > 1}<dt>Otras interfaces</dt><dd class="mono" title="El mismo equipo visto con otra placa de red (por ejemplo la Wi-Fi): mismo nombre que un host de Sentinel o que el equipo de la misma IP.">{d.macs.slice(1).join(" · ")}</dd>{/if}
        <dt>Fabricante</dt><dd>{d.vendor || (d.random_mac ? "No se sabe (MAC privada)" : "—")}</dd>
        <dt>Nombre en la red</dt><dd class="mono">{d.hostname ?? "—"}</dd>
        <dt>Nombre</dt><dd>{d.name}<span class="meta"> · {d.override?.name ? "puesto a mano" : `sale de ${NAME_FROM[d.name_from] ?? d.name_from}`}</span></dd>
        <dt>Visto por primera vez</dt><dd>{dayYear(d.first_seen)} {hourMin(d.first_seen)}</dd>
        <dt>Última vez</dt><dd title={d.last_seen ? undefined : NEVER_SEEN}>{d.last_seen ? seenText(d.last_seen, tick.now) : "— (ninguna fuente lo vio desde que Sentinel mira la red)"}</dd>
        <dt>Fuentes</dt><dd>{d.sources.map(sourceLabel).join(", ") || "—"}</dd>
        {#if d.host_id}<dt>Sentinel</dt><dd><a href={href("hosts", d.host_id)}>Ver en Hosts <ExternalLink size={11} /></a></dd>{/if}
      </dl>
    </section>

    {#if d.tailscale}
      {@const t = d.tailscale}
      <section>
        <h3 class="section-label"><Cloud size={12} /> Tailscale</h3>
        <dl class="kv">
          <dt>Estado</dt><dd><StateBadge tone={t.online ? "ok" : "off"} label={t.online ? "Online en el tailnet" : "Offline en el tailnet"} /></dd>
          <dt>Nombre</dt><dd class="mono">{t.dns_name || t.host_name}</dd>
          <dt>Sistema</dt><dd>{t.os || "—"}</dd>
          <dt>IPs</dt><dd class="mono">{t.ips.join(" · ")}</dd>
          <dt>Camino</dt><dd>{t.self ? "Es este server" : t.direct ? "Directo" : t.relay ? `Por el relay ${t.relay}` : "—"}</dd>
          {#if t.exit_node || t.exit_node_option}<dt>Exit node</dt><dd>{t.exit_node ? "El server sale a internet por este equipo" : "Se ofrece como exit node"}</dd>{/if}
          {#if !t.self}<dt>Tráfico con el server</dt><dd class="num">recibido {bytesText(t.rx_bytes)} · enviado {bytesText(t.tx_bytes)}</dd>{/if}
          {#if t.last_seen && !t.online}<dt>Visto en el tailnet</dt><dd>{ago(t.last_seen, tick.now)}</dd>{/if}
        </dl>
      </section>
    {/if}

    {#if d.ha}
      {@const attrs = Object.entries(d.ha.attrs ?? {}).filter(([k, v]) => HA_ATTR[k] && attrText(v))}
      <section>
        <h3 class="section-label">Router (por Home Assistant)</h3>
        <dl class="kv">
          <dt>Entidad</dt><dd class="mono">{d.ha.entity_id}</dd>
          <dt>Estado</dt><dd>{d.ha.state === "home" ? "Conectado al router" : d.ha.state === "not_home" ? "No está en el router" : d.ha.state}</dd>
          {#each attrs as [k, v] (k)}<dt>{HA_ATTR[k]}</dt><dd class="num">{VALUE[String(v).toLowerCase()] ?? attrText(v)}</dd>{/each}
        </dl>
        {#if attrs.some(([k]) => k === "up_speed" || k === "down_speed")}<p class="meta small">Velocidades según el router, como las publica la integración en Home Assistant.</p>{/if}
      </section>
    {/if}

    <section>
      <h3 class="section-label">Online en los últimos 7 días</h3>
      {#if x}
        <div class="pres" role="img" aria-label="Presencia por hora en los últimos 7 días">
          <span></span>
          {#each [0, 6, 12, 18] as h (h)}<span class="hh" style="grid-column: {h + 2} / span 6">{h} h</span>{/each}
          {#each grid as r (r.day)}
            <span class="dname meta">{day(r.day)}</span>
            {#each r.cells as c (c.t)}
              <span class="cell" class:future={c.v == null} style={c.v ? `--v: ${0.25 + c.v * 0.75}` : undefined} title={c.v == null ? "" : `${day(c.t)} ${hourMin(c.t)}: ${c.v ? `${num(c.v * 60)} min conectado` : "sin registro"}`}></span>
            {/each}
          {/each}
        </div>
        <p class="meta small">Cada cuadrito es una hora; más intenso, más tiempo conectado (de a 10 minutos). Vacío: no hubo señal.</p>
      {:else}
        <span class="skeleton" style="height: 120px"></span>
      {/if}
    </section>

    {#if d.net === "lan"}
      <section>
        <h3 class="section-label">DNS en 24 h{#if x?.dns_from} <span class="since">· desde las {hourMin(x.dns_from)}</span>{/if}</h3>
        {#if x?.dns_error}<Banner tone="warn" text={x.dns_error} />{/if}
        {#if x && (x.dns_hours.length || x.queries.length)}
          <p class="meta small num">{num(dnsTotal.q)} consultas, {num(dnsTotal.b)} bloqueadas{x.dns_from ? ` desde las ${hourMin(x.dns_from)} (cuando Sentinel empezó a leer el registro de AdGuard)` : ""}. Los dominios y las últimas consultas salen de las que Sentinel ya leyó.</p>
          {#if x.dns_hours.length}
            <TimeChart label="Consultas DNS por hora de este equipo" kind="bars" x={dns.x} ys={[dns.y]} series={[{ label: "Consultas", color: "--s1" }]} height={130} fmtY={(v) => num(v)} fmtTip={(v) => `${num(v)} consultas`} fmtX={(ms) => hourMin(ms)} />
          {/if}
          <div class="two">
            <div><h4>Más pedidos</h4><BarList label="Dominios más pedidos" items={x.top_domains.map((t) => ({ label: t.domain, n: t.n }))} empty="Sin consultas." /></div>
            <div><h4>Bloqueados</h4><BarList label="Dominios bloqueados" items={x.top_blocked.map((t) => ({ label: t.domain, n: t.n }))} empty="Nada bloqueado." /></div>
          </div>
          {#if x.queries.length}
            <h4>Últimas consultas</h4>
            <QueryTable queries={x.queries.slice(0, 30)} {devices} showClient={false} />
          {/if}
        {:else if x && !x.dns_error}
          <p class="meta small">Sin consultas DNS de este equipo: o no hay AdGuard (Settings → Red) o el equipo usa otro DNS.</p>
        {/if}
      </section>
    {/if}

    <section>
      <h3 class="section-label">Conexiones que pasan por el server</h3>
      {#if x?.conns.length}
        <ul class="conns">
          {#each x.conns.slice(0, 30) as c, i (i)}
            {@const mine = c.src.device_id === d.id}
            <li>
              <span class="mono meta">{c.proto}</span>
              <span class="ellipsis">{mine ? "→" : "←"} {other(mine ? c.dst : c.src)}{c.dst.port ? `:${c.dst.port}` : ""}</span>
              <span class="meta num">{c.bytes_out + c.bytes_in ? bytesText(c.bytes_out + c.bytes_in) : ""}{c.rate ? ` · ${rateText(c.rate)}` : ""}</span>
            </li>
          {/each}
        </ul>
      {:else if x}
        <p class="meta small">Ninguna ahora. Solo se ve lo que este equipo habla con el server (o a través de él): el resto de su tráfico va por el router.</p>
      {/if}
    </section>

    <section>
      <div class="ports-head">
        <h3 class="section-label">Open ports</h3>
        <span class="grow"></span>
        {#if d.ip}
          <button class="btn sm" onclick={scan} disabled={scanning} title="Corre nmap contra este equipo (los 100 puertos más comunes). Tarda hasta un minuto y es solo a pedido: Sentinel nunca escanea puertos solo.">
            <Radar size={13} /> {scanning ? "Escaneando… (hasta 1 min)" : portsAt ? "Volver a escanear" : "Port scan"}
          </button>
        {/if}
      </div>
      {#if portsAt}
        {#if ports.length}
          <ul class="ports">
            {#each ports as p (p.proto + p.port)}<li><span class="mono">{p.port}/{p.proto}</span> <span class="meta">{p.service ?? ""}</span></li>{/each}
          </ul>
        {:else}
          <p class="meta small">Ninguno abierto entre los 100 más comunes.</p>
        {/if}
        <p class="meta small">Escaneado {ago(portsAt, tick.now)}. Los puertos ayudan a saber el tipo (impresora, cámara, tele...).</p>
      {:else}
        <p class="meta small">Nunca se escaneó. El escaneo es a pedido y solo mira los 100 puertos más comunes.</p>
      {/if}
    </section>
  {/if}
</Drawer>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .big {
    display: grid;
    place-items: center;
    width: 44px;
    height: 44px;
    flex: none;
    border-radius: 10px;
    background: var(--surface-3);
    color: var(--text-2);
  }
  .titles {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .row1 {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .why {
    font-size: 12px;
  }
  .box {
    padding: 12px;
    border: 1px solid var(--line);
    border-radius: var(--radius);
    background: var(--surface-1);
  }
  .section-label {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
  }
  .since {
    text-transform: none;
    letter-spacing: 0;
    font-weight: 400;
    color: var(--text-3);
  }
  h4 {
    margin: 4px 0;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-2);
  }
  .kv {
    display: grid;
    grid-template-columns: 170px minmax(0, 1fr);
    gap: 5px 12px;
    margin: 0;
    font-size: 13px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .kv .chip {
    margin-left: 6px;
  }
  .mono {
    font-family: var(--mono);
    font-size: 12.5px;
  }
  .small {
    margin: 0;
    font-size: 12px;
  }
  .pres {
    display: grid;
    grid-template-columns: 52px repeat(24, minmax(8px, 1fr));
    gap: 2px;
    align-items: center;
  }
  .hh {
    font-size: 10.5px;
    color: var(--text-3);
  }
  .dname {
    font-size: 11.5px;
  }
  .cell {
    height: 14px;
    border-radius: 3px;
    background: var(--surface-3);
  }
  .cell[style] {
    background: color-mix(in srgb, var(--accent) calc(var(--v) * 100%), var(--surface-3));
  }
  .cell.future {
    background: none;
    outline: 1px dashed var(--line);
    outline-offset: -1px;
  }
  .two {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
    gap: 12px;
  }
  .conns,
  .ports {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 12.5px;
  }
  .conns li {
    display: grid;
    grid-template-columns: 44px minmax(0, 1fr) auto;
    gap: 10px;
  }
  .ports {
    flex-direction: row;
    flex-wrap: wrap;
    gap: 6px 14px;
  }
  .ports-head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .grow {
    flex: 1;
  }
</style>
